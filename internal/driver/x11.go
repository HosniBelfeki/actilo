package driver

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var geometryRe = regexp.MustCompile(`(\d+)x(\d+)`)

// X11Driver controls any Linux or Docker X11/Xvfb desktop using standard X11
// utilities (scrot / import, xdotool, xclip, xdg-open).
type X11Driver struct {
	display  string
	mu       sync.RWMutex
	overlays []OverlayShape
	heldKeys map[string]bool
	tree     atspiReader
	trust    bool // clicks on unread controls are fine here
}

// NewX11Driver creates an X11 desktop driver bound to the given DISPLAY (e.g. ":99").
func NewX11Driver(display string) *X11Driver {
	if strings.TrimSpace(display) == "" {
		display = os.Getenv("DISPLAY")
	}
	if strings.TrimSpace(display) == "" {
		display = ":99"
	}
	return &X11Driver{
		display:  display,
		heldKeys: make(map[string]bool),
	}
}

// X11Available reports whether an X display and xdotool are reachable.
func X11Available(display string) bool {
	if _, err := exec.LookPath("xdotool"); err != nil {
		return false
	}
	if _, err := exec.LookPath("scrot"); err != nil {
		if _, err2 := exec.LookPath("import"); err2 != nil {
			return false
		}
	}
	if display == "" {
		display = os.Getenv("DISPLAY")
	}
	return display != ""
}

// Capabilities reports X11Driver features.
func (x *X11Driver) Capabilities() Capabilities {
	return Capabilities{
		Name:          "x11",
		Accessibility: true,  // AT-SPI2, for the apps that support it
		NativeOverlay: false, // Rendered through Actilo dashboard WebSocket overlay layer
		MouseTakeover: true,
	}
}

// Capture captures the X11 root display into an image.Image via scrot or ImageMagick import.
func (x *X11Driver) Capture(ctx context.Context) (image.Image, error) {
	if _, err := exec.LookPath("scrot"); err == nil {
		tmp, err := os.CreateTemp("", "actilo-cap-*.png")
		if err != nil {
			return nil, err
		}
		tmpPath := tmp.Name()
		_ = tmp.Close()
		defer os.Remove(tmpPath)

		if _, err := x.run(ctx, "scrot", "--overwrite", "--silent", tmpPath); err == nil {
			data, rErr := os.ReadFile(tmpPath)
			if rErr != nil {
				return nil, rErr
			}
			return png.Decode(bytes.NewReader(data))
		}
	}

	// Fallback to ImageMagick `import -window root png:-`
	out, err := x.run(ctx, "import", "-window", "root", "png:-")
	if err != nil {
		return nil, fmt.Errorf("x11 capture failed (install scrot or imagemagick): %w", err)
	}
	return png.Decode(bytes.NewReader(out))
}

// Context gathers the active X11 window title, screen resolution, and cursor coordinates.
func (x *X11Driver) Context(ctx context.Context) (DesktopContext, error) {
	w, h := x.screenSize(ctx)
	cur, _ := x.CursorPosition(ctx)

	winTitle := ""
	if out, err := x.run(ctx, "xdotool", "getactivewindow", "getwindowname"); err == nil {
		winTitle = strings.TrimSpace(string(out))
	}

	selected := ""
	if _, err := exec.LookPath("xclip"); err == nil {
		if out, err := x.run(ctx, "xclip", "-o", "-selection", "primary"); err == nil {
			selected = strings.TrimSpace(string(out))
			if len(selected) > 500 {
				selected = selected[:500]
			}
		}
	}

	return DesktopContext{
		ActiveWindow: winTitle,
		SelectedText: selected,
		ScreenWidth:  w,
		ScreenHeight: h,
		CursorX:      cur.X,
		CursorY:      cur.Y,
		DriverName:   "x11",
	}, nil
}

// Elements reads the controls of the window in front (AT-SPI2). Apps without
// accessibility cannot be read: a click by position then needs approval, except
// on a desktop that holds nothing of value (ACTILO_TRUST_DESKTOP=true, set by
// the Docker sandbox).
func (x *X11Driver) Elements(ctx context.Context, redactPasswords bool) ([]Element, error) {
	nodes, err := x.tree.read(ctx)
	w, h := x.screenSize(ctx)
	els := atspiElements(nodes, w, h, redactPasswords)
	if x.trust {
		return els, nil
	}
	return els, err
}

// MoveMouse moves the X11 pointer smoothly or immediately based on speed.
func (x *X11Driver) MoveMouse(ctx context.Context, px, py int, speed string) error {
	if speed == "deliberate" || speed == "balanced" {
		cur, err := x.CursorPosition(ctx)
		if err == nil {
			steps := 6
			if speed == "deliberate" {
				steps = 12
			}
			for i := 1; i <= steps; i++ {
				ix := cur.X + (px-cur.X)*i/steps
				iy := cur.Y + (py-cur.Y)*i/steps
				if _, err := x.run(ctx, "xdotool", "mousemove", "--sync", strconv.Itoa(ix), strconv.Itoa(iy)); err != nil {
					return err
				}
				time.Sleep(12 * time.Millisecond)
			}
			return nil
		}
	}
	_, err := x.run(ctx, "xdotool", "mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py))
	return err
}

// Click moves to (px, py) and clicks the requested mouse button N times.
func (x *X11Driver) Click(ctx context.Context, px, py int, button string, count int) error {
	if count <= 0 {
		count = 1
	}
	if err := x.MoveMouse(ctx, px, py, "fast"); err != nil {
		return err
	}
	btn := x11Button(button)
	_, err := x.run(ctx, "xdotool", "click", "--repeat", strconv.Itoa(count), "--delay", "45", btn)
	return err
}

// Drag drags from (x1, y1) to (x2, y2).
func (x *X11Driver) Drag(ctx context.Context, x1, y1, x2, y2 int, button string) error {
	btn := x11Button(button)
	if err := x.MoveMouse(ctx, x1, y1, "fast"); err != nil {
		return err
	}
	if _, err := x.run(ctx, "xdotool", "mousedown", btn); err != nil {
		return err
	}
	defer func() { _, _ = x.run(context.Background(), "xdotool", "mouseup", btn) }()
	return x.MoveMouse(ctx, x2, y2, "balanced")
}

// Scroll scrolls at (px, py) in the given direction.
func (x *X11Driver) Scroll(ctx context.Context, px, py int, direction string, count int) error {
	if count <= 0 {
		count = 3
	}
	if px > 0 || py > 0 {
		if err := x.MoveMouse(ctx, px, py, "fast"); err != nil {
			return err
		}
	}
	btn := "5" // down
	switch direction {
	case "up":
		btn = "4"
	case "left":
		btn = "6"
	case "right":
		btn = "7"
	}
	_, err := x.run(ctx, "xdotool", "click", "--repeat", strconv.Itoa(count), "--delay", "25", btn)
	return err
}

// TypeText types text into the focused X11 window.
func (x *X11Driver) TypeText(ctx context.Context, text string) error {
	_, err := x.run(ctx, "xdotool", "type", "--clearmodifiers", "--delay", "12", "--", text)
	return err
}

// PressKey sends a key or key chord (e.g. "ctrl+l", "Return", "Escape").
func (x *X11Driver) PressKey(ctx context.Context, chord string, count int) error {
	if count <= 0 {
		count = 1
	}
	mapped := mapChordToXdotool(chord)
	for i := 0; i < count; i++ {
		if _, err := x.run(ctx, "xdotool", "key", "--clearmodifiers", mapped); err != nil {
			return err
		}
	}
	return nil
}

// HoldKey holds a key down until ReleaseKeys is called.
func (x *X11Driver) HoldKey(ctx context.Context, key string) error {
	mapped := mapChordToXdotool(key)
	x.mu.Lock()
	x.heldKeys[mapped] = true
	x.mu.Unlock()
	_, err := x.run(ctx, "xdotool", "keydown", mapped)
	return err
}

// ReleaseKeys releases a specific key or all held keys.
func (x *X11Driver) ReleaseKeys(ctx context.Context, key string) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if strings.TrimSpace(key) == "" {
		for k := range x.heldKeys {
			_, _ = x.run(ctx, "xdotool", "keyup", k)
		}
		x.heldKeys = make(map[string]bool)
		return nil
	}
	mapped := mapChordToXdotool(key)
	delete(x.heldKeys, mapped)
	_, err := x.run(ctx, "xdotool", "keyup", mapped)
	return err
}

// OpenApp launches a desktop application asynchronously on the X display.
func (x *X11Driver) OpenApp(ctx context.Context, target string) error {
	program, err := x11Program(target)
	if err != nil {
		return err
	}
	cmd := exec.Command(program)
	cmd.Env = append(os.Environ(), "DISPLAY="+x.display)
	return startAndForget(cmd)
}

// startAndForget starts a program that goes on by itself, and collects it when
// it ends, so that no dead process stays behind.
func startAndForget(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// x11Program resolves an open target to one program. Arguments are refused, as
// on macOS and Windows, so "open" can never become a command line.
func x11Program(target string) (string, error) {
	name := strings.TrimSpace(target)
	if name == "" {
		return "", fmt.Errorf("empty application target")
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("could not open %q: no program with that name (open takes a name, without arguments): %w", name, err)
	}
	return path, nil
}

// OpenURL launches an allowlisted URL via xdg-open.
func (x *X11Driver) OpenURL(ctx context.Context, rawURL string) error {
	cmd := exec.Command("xdg-open", rawURL)
	cmd.Env = append(os.Environ(), "DISPLAY="+x.display)
	return startAndForget(cmd)
}

// CursorPosition queries current physical cursor position on X11.
func (x *X11Driver) CursorPosition(ctx context.Context) (Point, error) {
	out, err := x.run(ctx, "xdotool", "getmouselocation", "--shell")
	if err != nil {
		return Point{}, err
	}
	var pt Point
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			switch strings.TrimSpace(k) {
			case "X":
				pt.X = n
			case "Y":
				pt.Y = n
			}
		}
	}
	return pt, nil
}

// AddOverlay registers a HUD overlay shape for live streaming.
func (x *X11Driver) AddOverlay(_ context.Context, shape OverlayShape) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	shape.CreatedAt = time.Now()
	if shape.ID != "" {
		filtered := x.overlays[:0]
		for _, o := range x.overlays {
			if o.ID != shape.ID {
				filtered = append(filtered, o)
			}
		}
		x.overlays = filtered
	}
	x.overlays = append(x.overlays, shape)
	return nil
}

// ClearOverlays clears one or all overlay shapes.
func (x *X11Driver) ClearOverlays(_ context.Context, id string) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if strings.TrimSpace(id) == "" {
		x.overlays = nil
		return nil
	}
	filtered := x.overlays[:0]
	for _, o := range x.overlays {
		if o.ID != id {
			filtered = append(filtered, o)
		}
	}
	x.overlays = filtered
	return nil
}

// Overlays returns active HUD overlay shapes.
func (x *X11Driver) Overlays() []OverlayShape {
	x.mu.RLock()
	defer x.mu.RUnlock()
	out := make([]OverlayShape, len(x.overlays))
	copy(out, x.overlays)
	return out
}

func (x *X11Driver) screenSize(ctx context.Context) (int, int) {
	if out, err := x.run(ctx, "xdotool", "getdisplaygeometry"); err == nil {
		fields := strings.Fields(string(out))
		if len(fields) >= 2 {
			w, err1 := strconv.Atoi(fields[0])
			h, err2 := strconv.Atoi(fields[1])
			if err1 == nil && err2 == nil && w > 0 && h > 0 {
				return w, h
			}
		}
	}
	if out, err := x.run(ctx, "xdpyinfo"); err == nil {
		if m := geometryRe.FindStringSubmatch(string(out)); len(m) == 3 {
			w, _ := strconv.Atoi(m[1])
			h, _ := strconv.Atoi(m[2])
			if w > 0 && h > 0 {
				return w, h
			}
		}
	}
	return 1280, 720
}

// run runs a command. Its error names the program, not the arguments, because
// the arguments can hold text the user typed.
func (x *X11Driver) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "DISPLAY="+x.display)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, fmt.Errorf("%s: %w (%s)", name, err, msg)
	}
	return stdout.Bytes(), nil
}

func x11Button(b string) string {
	switch strings.ToLower(strings.TrimSpace(b)) {
	case "right":
		return "3"
	case "middle":
		return "2"
	default:
		return "1"
	}
}

func mapChordToXdotool(chord string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(chord)), "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		switch p {
		case "ctrl", "control":
			out = append(out, "ctrl")
		case "alt", "option":
			out = append(out, "alt")
		case "cmd", "meta", "super", "win":
			out = append(out, "super")
		case "shift":
			out = append(out, "shift")
		case "enter", "return":
			out = append(out, "Return")
		case "esc", "escape":
			out = append(out, "Escape")
		case "tab":
			out = append(out, "Tab")
		case "space":
			out = append(out, "space")
		case "backspace":
			out = append(out, "BackSpace")
		case "delete", "del":
			out = append(out, "Delete")
		case "up":
			out = append(out, "Up")
		case "down":
			out = append(out, "Down")
		case "left":
			out = append(out, "Left")
		case "right":
			out = append(out, "Right")
		default:
			out = append(out, p)
		}
	}
	return strings.Join(out, "+")
}
