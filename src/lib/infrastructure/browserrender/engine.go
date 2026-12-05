package browserrender

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"

	"dockpipe/src/lib/domain/browser"
)

const (
	// Two MiB of PNG data fits the renderer's three MiB reply envelope after base64 encoding.
	MaxCaptureBytes = browser.MaxScreenshotBytes

	engineOperationTimeout = 15 * time.Second
	defaultViewportWidth   = 960
	defaultViewportHeight  = 600
	maxViewportWidth       = 1280
	maxViewportHeight      = 800
)

// ProxyDial opens one raw HTTP proxy stream through the session's authorized egress.
type ProxyDial func(context.Context) (net.Conn, error)

// Engine renders one ephemeral browser viewport and accepts bounded user input.
type Engine interface {
	Navigate(context.Context, string) error
	Capture(context.Context) ([]byte, error)
	Location(context.Context) (string, error)
	Input(context.Context, Action) error
	Close() error
}

// EngineConfig selects administrator-installed launch components and the viewport size.
// Width and Height default to 960 by 600 when both are zero.
type EngineConfig struct {
	ChromiumPath   string
	BubblewrapPath string
	SocatPath      string
	Width          int
	Height         int
}

// Action is a single browser input. Coordinates and scroll deltas are in viewport CSS pixels.
type Action struct {
	Kind   string  `json:"kind"`
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	DeltaX float64 `json:"delta_x,omitempty"`
	DeltaY float64 `json:"delta_y,omitempty"`
	Key    string  `json:"key,omitempty"`
	Text   string  `json:"text,omitempty"`
}

func (config EngineConfig) viewport() (int, int, error) {
	if config.Width == 0 && config.Height == 0 {
		return defaultViewportWidth, defaultViewportHeight, nil
	}

	if config.Width < 1 || config.Width > maxViewportWidth ||
		config.Height < 1 || config.Height > maxViewportHeight {
		return 0, 0, errors.New("browser renderer viewport must be within " +
			strconv.Itoa(maxViewportWidth) + " by " + strconv.Itoa(maxViewportHeight) + " pixels")
	}

	return config.Width, config.Height, nil
}
