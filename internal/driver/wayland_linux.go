//go:build linux

package driver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// WaylandDriver controls GNOME, KDE Plasma and other Wayland desktops through
// the desktop portal: the user allows it once, in a dialog of the desktop.
//
// Positions are in the desktop's own units over the shared monitor, whatever
// its scaling is.
type WaylandDriver struct {
	overlayList
	portal portal
	tree   atspiReader
	trust  bool // clicks on unread controls are fine here

	capture  sync.Mutex // one screenshot at a time
	noStream bool       // the picture stream does not work here

	mu   sync.Mutex
	last *Point // where Actilo moved the pointer to
	held []int32
}

// newWayland returns the driver when this desktop offers screen control. It
// does not ask the user yet.
func newWayland(cfg config.Config) (DesktopDriver, error) {
	d := &WaylandDriver{trust: cfg.TrustDesktop}
	d.portal.tokenFile = filepath.Join(config.DataDir(), "wayland-session")
	conn, err := d.portal.bus()
	if err != nil {
		return nil, err
	}
	for _, iface := range []string{portalRemote, portalCast} {
		if _, err := portalVersion(context.Background(), conn, iface); err != nil {
			_ = conn.Close()
			return nil, errors.New("this Wayland desktop does not offer screen control to apps (the RemoteDesktop portal). GNOME and KDE Plasma do. Use one of them, an X11 session, or --driver mock for the demo")
		}
	}
	return d, nil
}

// Capabilities reports WaylandDriver features. Wayland does not tell where the
// user's pointer is, so moving the mouse does not stop a run here.
func (d *WaylandDriver) Capabilities() Capabilities {
	return Capabilities{Name: "wayland", Accessibility: true}
}

// Context tells the window in front and the size of the shared monitor. It
// waits for the user to allow control, because the size is not known before.
func (d *WaylandDriver) Context(ctx context.Context) (DesktopContext, error) {
	dc := DesktopContext{DriverName: "wayland"}
	if err := d.portal.open(ctx); err != nil {
		return dc, err
	}
	dc.ScreenWidth, dc.ScreenHeight = d.portal.size()
	dc.ActiveWindow = d.tree.title(ctx)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.last != nil {
		dc.CursorX, dc.CursorY = d.last.X, d.last.Y
	}
	return dc, nil
}

// Capture takes a picture of the shared monitor. The picture stream is silent
// and shows exactly that monitor. Without GStreamer the screenshot portal is
// used, which can flash and covers all monitors.
func (d *WaylandDriver) Capture(ctx context.Context) (image.Image, error) {
	if err := d.portal.open(ctx); err != nil {
		return nil, err
	}
	d.capture.Lock()
	defer d.capture.Unlock()
	if !d.noStream {
		img, err := d.streamFrame(ctx)
		if err == nil {
			return img, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		d.noStream = true
	}
	return d.screenshot(ctx)
}

func (d *WaylandDriver) streamFrame(ctx context.Context) (image.Image, error) {
	gst, err := exec.LookPath("gst-launch-1.0")
	if err != nil {
		return nil, err
	}
	remote, node, err := d.portal.pipewire(ctx)
	if err != nil {
		return nil, err
	}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	// The first extra file is file descriptor 3 in the new process.
	cmd := exec.CommandContext(ctx, gst, "-q", "pipewiresrc", "fd=3", "path="+strconv.FormatUint(uint64(node), 10), "num-buffers=1",
		"!", "videoconvert", "!", "pngenc", "compression-level=1", "!", "fdsink", "fd=1")
	cmd.ExtraFiles = []*os.File{remote}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return png.Decode(&out)
}

func (d *WaylandDriver) screenshot(ctx context.Context) (image.Image, error) {
	conn, err := d.portal.bus()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, portalAskTime)
	defer cancel()
	begin := time.Now()
	res, err := d.portal.request(ctx, conn, portalShot+".Screenshot", map[string]dbus.Variant{"interactive": dbus.MakeVariant(false)}, "")
	if errors.Is(err, errPortalDenied) || errors.Is(err, errPortalFailed) {
		return nil, errors.New("the desktop did not allow a screenshot. Allow it, or install GStreamer with its PipeWire plugin (gstreamer1.0-tools and gstreamer1.0-pipewire)")
	}
	if err != nil {
		return nil, err
	}
	raw, _ := res["uri"].Value().(string)
	uri, err := url.Parse(raw)
	if err != nil || uri.Scheme != "file" {
		return nil, errors.New("the desktop gave no screenshot file")
	}
	data, err := os.ReadFile(uri.Path)
	if err != nil {
		return nil, err
	}
	// The desktop made this file for Actilo, often in the user's pictures. Only
	// a file that is as new as the request is removed.
	if st, err := os.Lstat(uri.Path); err == nil && st.Mode().IsRegular() && st.ModTime().After(begin.Add(-2*time.Second)) {
		_ = os.Remove(uri.Path)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	// A picture of several monitors has another shape than the shared one, and
	// every position in it would be wrong.
	w, h := d.portal.size()
	b := img.Bounds()
	if w <= 0 || h <= 0 || math.Abs(float64(b.Dx())/float64(w)*float64(h)/float64(b.Dy())-1) > 0.02 {
		return nil, errors.New("with several monitors, Actilo needs GStreamer with its PipeWire plugin. Install it, for example with: sudo apt install gstreamer1.0-tools gstreamer1.0-pipewire")
	}
	return img, nil
}

// unplacedError comes with controls whose position is not known. A click by
// position can then not be checked against them, as with a partial list.
type unplacedError struct{}

func (unplacedError) Error() string {
	return "this desktop does not tell where the controls are; click them with click_element and their id"
}

func (unplacedError) Is(target error) bool { return target == ErrControlsPartial }

// Elements reads the controls of the window in front. Wayland does not tell
// apps where windows are, so positions are only known when the window fills the
// monitor. Other controls can be clicked by id.
func (d *WaylandDriver) Elements(ctx context.Context, redactPasswords bool) ([]Element, error) {
	win, err := d.tree.readWindow(ctx)
	w, h := d.portal.size()
	var els []Element
	if w > 0 && win.Box == [4]int{0, 0, w, h} {
		els = atspiElements(win.Nodes, w, h, redactPasswords)
	} else {
		els = atspiUnplaced(win.Nodes, redactPasswords)
		if err == nil {
			err = unplacedError{}
		}
	}
	if d.trust {
		return els, nil
	}
	return els, err
}

// clickElement presses a control through its app, without the pointer.
func (d *WaylandDriver) clickElement(ctx context.Context, el Element) error {
	return d.tree.press(ctx, el)
}

func (d *WaylandDriver) pointTo(ctx context.Context, px, py int) error {
	if err := d.portal.open(ctx); err != nil {
		return err
	}
	w, h := d.portal.size()
	px, py = min(max(px, 0), max(w-1, 0)), min(max(py, 0), max(h-1, 0))
	d.portal.mu.Lock()
	stream := d.portal.stream
	d.portal.mu.Unlock()
	if err := d.portal.notify(ctx, "PointerMotionAbsolute", stream, float64(px), float64(py)); err != nil {
		return err
	}
	d.mu.Lock()
	d.last = &Point{X: px, Y: py}
	d.mu.Unlock()
	return nil
}

// MoveMouse moves the pointer, in small steps unless speed is "fast".
func (d *WaylandDriver) MoveMouse(ctx context.Context, px, py int, speed string) error {
	d.mu.Lock()
	from := d.last
	d.mu.Unlock()
	steps := map[string]int{"balanced": 6, "deliberate": 12}[speed]
	if from != nil {
		for i := 1; i < steps; i++ {
			if err := d.pointTo(ctx, from.X+(px-from.X)*i/steps, from.Y+(py-from.Y)*i/steps); err != nil {
				return err
			}
			if err := sleepCtx(ctx, 12*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return d.pointTo(ctx, px, py)
}

func waylandButton(name string) int32 {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "right":
		return 0x111
	case "middle":
		return 0x112
	default:
		return 0x110
	}
}

// up releases what was pressed, also when the run was stopped meanwhile.
func (d *WaylandDriver) up(method string, code int32) error {
	return d.portal.notify(context.Background(), method, code, uint32(0))
}

// Click moves to (px, py) and clicks the requested mouse button count times.
func (d *WaylandDriver) Click(ctx context.Context, px, py int, button string, count int) error {
	if err := d.pointTo(ctx, px, py); err != nil {
		return err
	}
	btn := waylandButton(button)
	for i := 0; i < max(count, 1); i++ {
		// The app needs a moment to see where the pointer is.
		if err := sleepCtx(ctx, 40*time.Millisecond); err != nil {
			return err
		}
		if err := d.portal.notify(ctx, "PointerButton", btn, uint32(1)); err != nil {
			return errors.Join(err, d.up("PointerButton", btn))
		}
		_ = sleepCtx(ctx, 25*time.Millisecond)
		if err := d.up("PointerButton", btn); err != nil {
			return err
		}
	}
	return nil
}

// Drag drags from (x1, y1) to (x2, y2).
func (d *WaylandDriver) Drag(ctx context.Context, x1, y1, x2, y2 int, button string) error {
	if err := d.pointTo(ctx, x1, y1); err != nil {
		return err
	}
	if err := sleepCtx(ctx, 40*time.Millisecond); err != nil {
		return err
	}
	btn := waylandButton(button)
	err := d.portal.notify(ctx, "PointerButton", btn, uint32(1))
	if err == nil {
		_ = sleepCtx(ctx, 60*time.Millisecond)
		err = d.MoveMouse(ctx, x2, y2, "deliberate")
		_ = sleepCtx(ctx, 60*time.Millisecond)
	}
	return errors.Join(err, d.up("PointerButton", btn))
}

// Scroll scrolls at (px, py), or where the pointer is when both are zero.
func (d *WaylandDriver) Scroll(ctx context.Context, px, py int, direction string, count int) error {
	if count <= 0 {
		count = 3
	}
	if px > 0 || py > 0 {
		if err := d.pointTo(ctx, px, py); err != nil {
			return err
		}
	} else if err := d.portal.open(ctx); err != nil {
		return err
	}
	axis, step := uint32(0), int32(1)
	switch direction {
	case "up":
		step = -1
	case "left":
		axis, step = 1, -1
	case "right":
		axis = 1
	}
	for range count {
		if err := d.portal.notify(ctx, "PointerAxisDiscrete", axis, step); err != nil {
			return err
		}
		if err := sleepCtx(ctx, 25*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// TypeText types into the window that has the keyboard.
func (d *WaylandDriver) TypeText(ctx context.Context, text string) error {
	if err := d.portal.open(ctx); err != nil {
		return err
	}
	d.portal.mu.Lock()
	clipboard := d.portal.clipboard
	d.portal.mu.Unlock()
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if i > 0 {
			if err := d.typeKeys(ctx, "\n"); err != nil {
				return err
			}
		}
		// GNOME has no keys for characters outside the keyboard layout, and does
		// not say so. Such a line goes through the clipboard.
		var err error
		if clipboard && strings.ContainsFunc(line, func(r rune) bool { return r > 0x7e }) {
			err = d.portal.paste(ctx, line, func() error { return d.tap(ctx, []int32{keysymControl, 'v'}) })
		} else {
			err = d.typeKeys(ctx, line)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *WaylandDriver) typeKeys(ctx context.Context, text string) error {
	for _, r := range text {
		sym := runeKeysym(r)
		if sym == 0 {
			continue
		}
		if err := d.tap(ctx, []int32{sym}); err != nil {
			return err
		}
		if err := sleepCtx(ctx, 8*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// tap presses keys in order and releases them in reverse. Every key that was
// pressed is released, whatever happens.
func (d *WaylandDriver) tap(ctx context.Context, syms []int32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var errs []error
	pressed := 0
	for _, sym := range syms {
		pressed++
		if err := d.portal.notify(ctx, "KeyboardKeysym", sym, uint32(1)); err != nil {
			errs = append(errs, err)
			break
		}
	}
	for i := pressed - 1; i >= 0; i-- {
		if err := d.up("KeyboardKeysym", syms[i]); err != nil && len(errs) == 0 {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// PressKey sends a key or key chord, such as "ctrl+l", "Return" or "Escape".
func (d *WaylandDriver) PressKey(ctx context.Context, chord string, count int) error {
	syms, err := chordKeysyms(chord)
	if err != nil {
		return err
	}
	if err := d.portal.open(ctx); err != nil {
		return err
	}
	for i := 0; i < max(count, 1); i++ {
		if i > 0 {
			if err := sleepCtx(ctx, 30*time.Millisecond); err != nil {
				return err
			}
		}
		if err := d.tap(ctx, syms); err != nil {
			return err
		}
	}
	return nil
}

// HoldKey holds a key down until ReleaseKeys is called.
func (d *WaylandDriver) HoldKey(ctx context.Context, key string) error {
	syms, err := chordKeysyms(key)
	if err != nil {
		return err
	}
	if err := d.portal.open(ctx); err != nil {
		return err
	}
	for _, sym := range syms {
		d.mu.Lock()
		d.held = append(d.held, sym)
		d.mu.Unlock()
		if err := d.portal.notify(ctx, "KeyboardKeysym", sym, uint32(1)); err != nil {
			return err
		}
	}
	return nil
}

// ReleaseKeys releases a specific key or all held keys.
func (d *WaylandDriver) ReleaseKeys(_ context.Context, key string) error {
	var only map[int32]bool
	if strings.TrimSpace(key) != "" {
		syms, err := chordKeysyms(key)
		if err != nil {
			return err
		}
		only = map[int32]bool{}
		for _, s := range syms {
			only[s] = true
		}
	}
	d.mu.Lock()
	var release, keep []int32
	for _, s := range d.held {
		if only == nil || only[s] {
			release = append(release, s)
		} else {
			keep = append(keep, s)
		}
	}
	d.held = keep
	d.mu.Unlock()
	var errs []error
	for i := len(release) - 1; i >= 0; i-- {
		errs = append(errs, d.up("KeyboardKeysym", release[i]))
	}
	return errors.Join(errs...)
}

// OpenApp starts a program by name.
func (d *WaylandDriver) OpenApp(_ context.Context, target string) error {
	program, err := x11Program(target)
	if err != nil {
		return err
	}
	return startAndForget(exec.Command(program))
}

// OpenURL opens an allowlisted URL in the user's browser.
func (d *WaylandDriver) OpenURL(_ context.Context, rawURL string) error {
	return startAndForget(exec.Command("xdg-open", rawURL))
}

// CursorPosition is not known: Wayland does not tell where the user's pointer
// is. The caller must not take an old position for it.
func (d *WaylandDriver) CursorPosition(context.Context) (Point, error) {
	return Point{}, fmt.Errorf("a Wayland desktop does not tell where the pointer is")
}
