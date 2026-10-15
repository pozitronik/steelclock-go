package driver

import (
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/pozitronik/steelclock-go/internal/display"
)

// Sentinel errors for Client
var (
	ErrDeviceNotConnected = errors.New("device not connected")
	ErrResolutionNotFound = errors.New("resolution not found in data")
)

// Client wraps HIDDriver and implements display.Backend interface
// This allows the direct driver to be used interchangeably with the GameSense client
type Client struct {
	driver *HIDDriver
	width  int
	height int

	mu               sync.Mutex
	disconnectLogged bool // prevents log spam on disconnect
	brightness       *int // last requested brightness, re-applied after a reconnect

	reconnectMu sync.Mutex // serializes reconnect attempts from different goroutines
}

// Ensure Client implements display.Backend
var _ display.Backend = (*Client)(nil)

// Compile-time check that Client implements optional interfaces when protocol supports them.
// These are checked at runtime via type assertions on the protocol.
var (
	_ display.BrightnessControl = (*Client)(nil)
	_ display.UIControl         = (*Client)(nil)
	_ display.Reconnectable     = (*Client)(nil)
)

// NewClient creates a new direct driver client
func NewClient(cfg Config) (*Client, error) {
	driver := NewDriver(cfg)

	if err := driver.Open(); err != nil {
		_ = driver.Close() // Clean up any partial resources
		return nil, fmt.Errorf("failed to open device: %w", err)
	}

	log.Printf("Direct driver connected to device: VID_%04X PID_%04X path=%s",
		driver.deviceInfo.VID, driver.deviceInfo.PID, driver.deviceInfo.Path)

	return &Client{
		driver: driver,
		width:  cfg.Width,
		height: cfg.Height,
	}, nil
}

// RegisterGame is a no-op for direct driver (device doesn't need registration)
func (c *Client) RegisterGame(_ string, _ int) error {
	log.Printf("Direct driver: RegisterGame (no-op)")
	return nil
}

// BindScreenEvent is a no-op for direct driver
func (c *Client) BindScreenEvent(_, _ string) error {
	log.Printf("Direct driver: BindScreenEvent (no-op)")
	return nil
}

// SendScreenData sends the bitmap data directly to the display
// bitmapData is an array of 640 bytes, each representing packed pixels
func (c *Client) SendScreenData(_ string, bitmapData []byte) error {
	if !c.driver.IsConnected() {
		c.logDisconnectOnce("device disconnected, skipping frames until reconnected")
		return ErrDeviceNotConnected
	}

	if err := c.driver.SendFrame(bitmapData); err != nil {
		c.logDisconnectOnce(fmt.Sprintf("device disconnected: %v", err))
		return err
	}

	return nil
}

// logDisconnectOnce logs a disconnection only once until the next reconnect,
// to avoid log spam while frames keep failing.
func (c *Client) logDisconnectOnce(msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.disconnectLogged {
		log.Printf("Direct driver: %s", msg)
		c.disconnectLogged = true
	}
}

// SendHeartbeat checks connection and attempts to reconnect if needed
func (c *Client) SendHeartbeat() error {
	if !c.driver.IsConnected() {
		log.Printf("Direct driver: attempting reconnect...")
		if err := c.Reconnect(); err != nil {
			log.Printf("Direct driver: reconnect failed: %v", err)
			return err
		}
	}
	return nil
}

// Reconnect reopens the device if it is disconnected. Failed attempts are not
// logged, so it can be retried frequently while the device is unplugged. After a
// successful reconnect the last requested brightness is re-applied, since a
// device that was unplugged has reset it.
func (c *Client) Reconnect() error {
	c.reconnectMu.Lock()
	defer c.reconnectMu.Unlock()

	if c.driver.IsConnected() {
		return nil
	}
	if err := c.driver.Reconnect(); err != nil {
		return err
	}
	log.Printf("Direct driver: reconnected successfully")

	c.mu.Lock()
	c.disconnectLogged = false // so the next disconnect gets logged
	brightness := c.brightness
	c.mu.Unlock()

	if brightness != nil {
		if err := c.sendBrightness(*brightness); err != nil {
			log.Printf("Direct driver: failed to re-apply brightness after reconnect: %v", err)
		}
	}
	return nil
}

// RemoveGame closes the driver connection
func (c *Client) RemoveGame() error {
	log.Printf("Direct driver: closing connection")
	return c.driver.Close()
}

// Close releases the HID device handle (display.Closer). Safe to call more
// than once.
func (c *Client) Close() error {
	return c.driver.Close()
}

// IsConnected returns true if the device is connected
func (c *Client) IsConnected() bool {
	return c.driver.IsConnected()
}

// DeviceInfo returns information about the connected device
func (c *Client) DeviceInfo() DeviceInfo {
	return c.driver.DeviceInfo()
}

// Driver returns the underlying HID driver
func (c *Client) Driver() *HIDDriver {
	return c.driver
}

// SetBrightness sets the display brightness if the device protocol supports it.
// Level ranges from 0 (off) to 10 (maximum). No-op for protocols without brightness support.
func (c *Client) SetBrightness(level int) error {
	c.mu.Lock()
	c.brightness = &level
	c.mu.Unlock()
	return c.sendBrightness(level)
}

// sendBrightness sends a brightness command if the device protocol supports it.
func (c *Client) sendBrightness(level int) error {
	if bs, ok := c.driver.protocol.(BrightnessSupport); ok {
		packet := bs.BuildBrightnessPacket(level)
		if err := c.driver.SendRawPacket(packet); err != nil {
			return fmt.Errorf("failed to set brightness: %w", err)
		}
		log.Printf("Direct driver: brightness set to %d", level)
	}
	return nil
}

// ReturnToUI sends a command to return to the device's native UI.
// No-op for protocols (or protocol variants) without UI return support.
func (c *Client) ReturnToUI() error {
	uis, ok := c.driver.protocol.(UIReturnSupport)
	if !ok {
		return nil
	}
	packet := uis.BuildReturnToUIPacket()
	if packet == nil {
		return nil
	}

	send := c.driver.SendRawPacket
	if protocolReturnsToUIWithOutputReport(c.driver.protocol) {
		send = c.driver.SendRawOutputPacket
	}
	if err := send(packet); err != nil {
		return fmt.Errorf("failed to return to UI: %w", err)
	}
	log.Printf("Direct driver: returned to device UI")
	return nil
}

// SupportsMultipleEvents returns false - USB HID doesn't benefit from HTTP batching optimization
func (c *Client) SupportsMultipleEvents() bool {
	return false
}

// SendScreenDataMultiRes sends screen data for the resolution matching the driver's configured dimensions.
// Other resolutions in the map are ignored.
func (c *Client) SendScreenDataMultiRes(_ string, resolutionData map[string][]byte) error {
	// Find our resolution in the map
	key := fmt.Sprintf("image-data-%dx%d", c.width, c.height)
	if data, ok := resolutionData[key]; ok {
		return c.SendScreenData("", data)
	}
	return fmt.Errorf("resolution %dx%d: %w", c.width, c.height, ErrResolutionNotFound)
}

// SendMultipleScreenData sends the last frame from the batch.
// USB HID doesn't benefit from batching (no HTTP overhead), so only the most recent frame is sent.
func (c *Client) SendMultipleScreenData(_ string, frames [][]byte) error {
	if len(frames) > 0 {
		return c.SendScreenData("", frames[len(frames)-1])
	}
	return nil
}
