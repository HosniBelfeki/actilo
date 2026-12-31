// Package driver abstracts OS desktop capture, input synthesis,
// accessibility tree inspection, and transparent overlay annotations.
package driver

import (
	"context"
	"errors"
	"image"
	"time"
)

// Point represents a 2D pixel or normalized coordinate.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Element describes an interactive UI control from the OS accessibility tree
// (Windows UIA, macOS AX, Linux AT-SPI2, or the virtual desktop simulator).
type Element struct {
	ID       int    `json:"id"`
	Role     string `json:"role"`
	Label    string `json:"label"`
	Value    string `json:"value,omitempty"`
	X        int    `json:"x"`      // Normalized 0..1000 center X
	Y        int    `json:"y"`      // Normalized 0..1000 center Y
	Width    int    `json:"width"`  // Normalized 0..1000 width
	Height   int    `json:"height"` // Normalized 0..1000 height
	Redacted bool   `json:"redacted,omitempty"`

	// NoPosition means that the desktop does not tell where the control is. It
	// can only be clicked by id.
	NoPosition bool `json:"no_position,omitempty"`

	ref string // names the control in the app, when the driver knows it
}

// SameControl reports whether two elements are one control of the app. known
// is false when the driver has no lasting name for them.
func (e Element) SameControl(other Element) (same, known bool) {
	if e.ref == "" || other.ref == "" {
		return false, false
	}
	return e.ref == other.ref && e.Role == other.Role && e.Label == other.Label, true
}

// ClickElement clicks a control of the list: at (px, py), or through its app
// when its position is not known.
func ClickElement(ctx context.Context, d DesktopDriver, el Element, px, py int) error {
	if !el.NoPosition {
		return d.Click(ctx, px, py, "left", 1)
	}
	if c, ok := d.(interface {
		clickElement(context.Context, Element) error
	}); ok {
		return c.clickElement(ctx, el)
	}
	return errors.New("the position of this control is not known")
}

// DragPath drags through all the points without letting go, to draw a curve or
// sign a form. A driver that cannot do that draws it as one drag after another.
func DragPath(ctx context.Context, d DesktopDriver, path []Point, button string) error {
	if len(path) < 2 {
		return errors.New("a drag needs two points")
	}
	if p, ok := d.(interface {
		dragPath(context.Context, []Point, string) error
	}); ok && len(path) > 2 {
		return p.dragPath(ctx, path, button)
	}
	for i := 1; i < len(path); i++ {
		if err := d.Drag(ctx, path[i-1].X, path[i-1].Y, path[i].X, path[i].Y, button); err != nil {
			return err
		}
	}
	return nil
}

// OverlayShape represents a visual guide rendered on top of the desktop.
type OverlayShape struct {
	ID        string    `json:"id,omitempty"`
	Kind      string    `json:"kind"` // point, rect, circle, arrow, label, caption, border
	X         int       `json:"x"`
	Y         int       `json:"y"`
	X2        int       `json:"x2,omitempty"`
	Y2        int       `json:"y2,omitempty"`
	Radius    int       `json:"radius,omitempty"`
	Color     string    `json:"color,omitempty"`
	Text      string    `json:"text,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// DesktopContext captures foreground application metadata for the LLM turn.
type DesktopContext struct {
	ActiveWindow string `json:"active_window"`
	SelectedText string `json:"selected_text,omitempty"`
	ScreenWidth  int    `json:"screen_width"`
	ScreenHeight int    `json:"screen_height"`
	CursorX      int    `json:"cursor_x"` // Physical pixel X
	CursorY      int    `json:"cursor_y"` // Physical pixel Y
	DriverName   string `json:"driver_name"`
}

// Capabilities advertises what the active driver supports.
type Capabilities struct {
	Name          string `json:"name"`
	Accessibility bool   `json:"accessibility"`
	NativeOverlay bool   `json:"native_overlay"`
	MouseTakeover bool   `json:"mouse_takeover"`
}

// ErrControlsUnread means the window in front has controls that could not be
// read in time. A click by position can then not be checked against the
// control under it.
var ErrControlsUnread = errors.New("the controls of the window in front could not be read in time")

// ErrControlsPartial comes with a list that does not hold every control of the
// window in front.
var ErrControlsPartial = errors.New("the window in front has more controls than this list")

// DesktopDriver is the cross-platform interface implemented by X11, Mock, and
// future native Win32/macOS drivers.
type DesktopDriver interface {
	Capabilities() Capabilities
	Capture(ctx context.Context) (image.Image, error)
	Context(ctx context.Context) (DesktopContext, error)
	Elements(ctx context.Context, redactPasswords bool) ([]Element, error)

	MoveMouse(ctx context.Context, px, py int, speed string) error
	Click(ctx context.Context, px, py int, button string, count int) error
	Drag(ctx context.Context, x1, y1, x2, y2 int, button string) error
	Scroll(ctx context.Context, px, py int, direction string, count int) error
	TypeText(ctx context.Context, text string) error
	PressKey(ctx context.Context, chord string, count int) error
	HoldKey(ctx context.Context, key string) error
	ReleaseKeys(ctx context.Context, key string) error
	OpenApp(ctx context.Context, target string) error
	OpenURL(ctx context.Context, rawURL string) error
	CursorPosition(ctx context.Context) (Point, error)

	AddOverlay(ctx context.Context, shape OverlayShape) error
	ClearOverlays(ctx context.Context, id string) error
	Overlays() []OverlayShape
}
