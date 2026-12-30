package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MacDriver controls the macOS desktop with tools every Mac ships with:
// screencapture for the screen, osascript (JavaScript for Automation) for
// Quartz mouse and keyboard events, System Events for shortcuts and the
// accessibility tree, and open for apps and links. It needs no cgo and no
// extra install, so the same binary cross-compiles from any OS.
//
// macOS asks for two permissions for the app that runs Actilo (Terminal,
// iTerm, or the Actilo app): Screen Recording and Accessibility. System
// Events also asks once for Automation.
//
// Coordinates: the driver speaks screenshot pixels, like the other drivers.
// On a Retina display a screenshot has two pixels per point, and Quartz
// events use points, so every coordinate is divided by the measured scale.
type MacDriver struct {
	mu        sync.RWMutex
	overlays  []OverlayShape
	held      map[string]int // held key -> key code
	heldFlags int

	scale   float64 // screenshot pixels per point; 0 until measured
	pointsW float64
	pointsH float64

	elements bool
	run      func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// NewMacDriver creates the macOS driver. ACTILO_MAC_ELEMENTS=0 turns off the
// accessibility tree (it is read through System Events, which can be slow in
// very large windows).
func NewMacDriver() *MacDriver {
	return &MacDriver{
		held:     make(map[string]int),
		elements: os.Getenv("ACTILO_MAC_ELEMENTS") != "0",
		run:      runQuiet,
	}
}

// MacAvailable reports whether this host is a Mac with the tools the driver uses.
func MacAvailable() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	for _, tool := range []string{"screencapture", "osascript", "open"} {
		if _, err := exec.LookPath(tool); err != nil {
			return false
		}
	}
	return true
}

// Capabilities reports MacDriver features.
func (m *MacDriver) Capabilities() Capabilities {
	return Capabilities{
		Name:          "macos",
		Accessibility: m.elements,
		NativeOverlay: false, // drawn by the Actilo pill and dashboard
		MouseTakeover: true,
	}
}

// Capture takes a silent screenshot of the main display.
func (m *MacDriver) Capture(ctx context.Context) (image.Image, error) {
	tmp, err := os.CreateTemp("", "actilo-cap-*.png")
	if err != nil {
		return nil, err
	}
	path := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(path)

	if _, err := m.run(ctx, "screencapture", "-x", "-m", "-t", "png", path); err != nil {
		return nil, fmt.Errorf("macos capture failed (allow Screen Recording for the app that runs Actilo): %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("macos capture: %w", err)
	}
	m.mu.RLock()
	known := m.pointsW > 0
	m.mu.RUnlock()
	if !known {
		_, _ = m.info(ctx)
	}
	m.mu.Lock()
	if m.pointsW > 0 {
		m.scale = float64(img.Bounds().Dx()) / m.pointsW
	}
	m.mu.Unlock()
	return img, nil
}

type macInfo struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	App   string  `json:"app"`
	Title string  `json:"title"`
}

func (m *MacDriver) info(ctx context.Context) (macInfo, error) {
	var in macInfo
	out, err := m.jxa(ctx, jxaInfo)
	if err != nil {
		return in, err
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &in); err != nil {
		return in, fmt.Errorf("macos info: %w", err)
	}
	if in.W > 0 && in.H > 0 {
		m.mu.Lock()
		m.pointsW, m.pointsH = in.W, in.H
		m.mu.Unlock()
	}
	return in, nil
}

// Context reports the frontmost app and window, the screen size in
// screenshot pixels, and the cursor.
func (m *MacDriver) Context(ctx context.Context) (DesktopContext, error) {
	in, err := m.info(ctx)
	if err != nil {
		return DesktopContext{DriverName: "macos"}, err
	}
	s := m.pixelScale()
	active := in.App
	if in.Title != "" && in.Title != in.App {
		active = in.Title + " - " + in.App
	}
	return DesktopContext{
		ActiveWindow: active,
		ScreenWidth:  int(math.Round(in.W * s)),
		ScreenHeight: int(math.Round(in.H * s)),
		CursorX:      int(math.Round(in.X * s)),
		CursorY:      int(math.Round(in.Y * s)),
		DriverName:   "macos",
	}, nil
}

func (m *MacDriver) pixelScale() float64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.scale > 0 {
		return m.scale
	}
	return 1
}

// toPoints converts screenshot pixels to Quartz points.
func (m *MacDriver) toPoints(px, py int) (string, string) {
	s := m.pixelScale()
	return fmtNum(float64(px) / s), fmtNum(float64(py) / s)
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'f', 1, 64) }

type macElement struct {
	Role  string  `json:"role"`
	Sub   string  `json:"sub"`
	Label string  `json:"label"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
}

// macRead is the answer of the elements script. State is "ok", "partial" when
// the window has more controls than the list, or "none" without a window.
type macRead struct {
	State string       `json:"state"`
	Els   []macElement `json:"els"`
}

// Elements reads the controls of the frontmost window through the macOS
// accessibility tree. Without a full list it says so (ErrControlsUnread,
// ErrControlsPartial), because a click on an unknown spot then needs approval.
func (m *MacDriver) Elements(ctx context.Context, redactPasswords bool) ([]Element, error) {
	if !m.elements {
		return nil, ErrControlsUnread
	}
	m.mu.RLock()
	w, h := m.pointsW, m.pointsH
	m.mu.RUnlock()
	if w <= 0 || h <= 0 {
		in, err := m.info(ctx)
		if err != nil || in.W <= 0 || in.H <= 0 {
			return nil, ErrControlsUnread
		}
		w, h = in.W, in.H
	}
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := m.jxa(tctx, jxaElements, "400", "24", "2800")
	if err != nil {
		return nil, ErrControlsUnread
	}
	var raw macRead
	if err := json.Unmarshal(bytes.TrimSpace(out), &raw); err != nil {
		return nil, ErrControlsUnread
	}
	els := macElementsToElements(raw.Els, w, h, redactPasswords)
	if len(els) == 0 {
		return nil, ErrControlsUnread // the app may draw its controls by itself
	}
	switch raw.State {
	case "ok":
		return els, nil
	case "partial":
		return els, ErrControlsPartial
	default:
		return nil, ErrControlsUnread
	}
}

func macElementsToElements(raw []macElement, w, h float64, redactPasswords bool) []Element {
	var els []Element
	for _, r := range raw {
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		cx := (r.X + r.W/2) / w * 1000
		cy := (r.Y + r.H/2) / h * 1000
		if cx < 0 || cy < 0 || cx > 1000 || cy > 1000 {
			continue
		}
		e := Element{
			ID:     len(els) + 1,
			Role:   strings.TrimPrefix(r.Role, "AX"),
			Label:  strings.TrimSpace(r.Label),
			X:      int(math.Round(cx)),
			Y:      int(math.Round(cy)),
			Width:  int(math.Round(r.W / w * 1000)),
			Height: int(math.Round(r.H / h * 1000)),
		}
		if redactPasswords && (r.Role == "AXSecureTextField" || r.Sub == "AXSecureTextField") {
			e.Redacted = true
		}
		els = append(els, e)
	}
	return els
}

// MoveMouse moves the pointer, in steps for the slower speeds.
func (m *MacDriver) MoveMouse(ctx context.Context, px, py int, speed string) error {
	steps := "1"
	switch speed {
	case "balanced":
		steps = "8"
	case "deliberate":
		steps = "16"
	}
	x, y := m.toPoints(px, py)
	_, err := m.jxa(ctx, jxaMove, x, y, steps, strconv.Itoa(m.flags()))
	return err
}

// Click clicks the button count times at (px, py).
func (m *MacDriver) Click(ctx context.Context, px, py int, button string, count int) error {
	if count <= 0 {
		count = 1
	}
	b, down, up, _ := macButton(button)
	x, y := m.toPoints(px, py)
	_, err := m.jxa(ctx, jxaClick, x, y, strconv.Itoa(b), strconv.Itoa(down), strconv.Itoa(up), strconv.Itoa(count), strconv.Itoa(m.flags()))
	return err
}

// Drag presses at (x1, y1), moves to (x2, y2) and releases.
func (m *MacDriver) Drag(ctx context.Context, x1, y1, x2, y2 int, button string) error {
	b, down, up, dragged := macButton(button)
	ax, ay := m.toPoints(x1, y1)
	bx, by := m.toPoints(x2, y2)
	_, err := m.jxa(ctx, jxaDrag, ax, ay, bx, by, strconv.Itoa(b), strconv.Itoa(down), strconv.Itoa(up), strconv.Itoa(dragged), strconv.Itoa(m.flags()))
	return err
}

// Scroll scrolls count notches at (px, py), or where the pointer is when
// both are zero.
func (m *MacDriver) Scroll(ctx context.Context, px, py int, direction string, count int) error {
	if count <= 0 {
		count = 3
	}
	dy, dx := macScrollDelta(direction)
	x, y := m.toPoints(px, py)
	at := "0"
	if px > 0 || py > 0 {
		at = "1"
	}
	_, err := m.jxa(ctx, jxaScroll, x, y, strconv.Itoa(dy), strconv.Itoa(dx), strconv.Itoa(count), at)
	return err
}

// macScrollDelta returns the line deltas for one notch: positive dy scrolls
// up, positive dx scrolls left (Quartz wheel axes 1 and 2).
func macScrollDelta(direction string) (dy, dx int) {
	switch strings.ToLower(direction) {
	case "up":
		return 3, 0
	case "left":
		return 0, 3
	case "right":
		return 0, -3
	default:
		return -3, 0
	}
}

// TypeText enters text by pasting it, then puts back what was on the
// clipboard. Pasting works for every language and keyboard layout, where
// synthetic key presses would follow the US layout.
func (m *MacDriver) TypeText(ctx context.Context, text string) error {
	if text == "" {
		return nil
	}
	_, err := m.jxa(ctx, jxaType, text)
	return err
}

// PressKey presses a key or chord, such as "cmd+l", "Return" or "cmd+shift+t".
func (m *MacDriver) PressKey(ctx context.Context, chord string, count int) error {
	if count <= 0 {
		count = 1
	}
	c, err := parseMacChord(chord)
	if err != nil {
		return err
	}
	args := []string{c.Char, strconv.Itoa(c.KeyCode), strconv.Itoa(count)}
	args = append(args, c.Using...)
	_, err = m.jxa(ctx, jxaKeys, args...)
	return err
}

// HoldKey holds a modifier or named key until ReleaseKeys.
func (m *MacDriver) HoldKey(ctx context.Context, key string) error {
	code, flag, err := macHoldKey(key)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.held[strings.ToLower(strings.TrimSpace(key))] = code
	m.heldFlags |= flag
	flags := m.heldFlags
	m.mu.Unlock()
	_, err = m.jxa(ctx, jxaHold, strconv.Itoa(code), strconv.Itoa(flags), "1", strconv.FormatBool(flag != 0))
	return err
}

// ReleaseKeys releases one held key, or all of them when key is empty.
func (m *MacDriver) ReleaseKeys(ctx context.Context, key string) error {
	m.mu.Lock()
	release := map[string]int{}
	if strings.TrimSpace(key) == "" {
		release = m.held
		m.held = make(map[string]int)
		m.heldFlags = 0
	} else {
		k := strings.ToLower(strings.TrimSpace(key))
		if code, ok := m.held[k]; ok {
			release[k] = code
			delete(m.held, k)
		} else if code, _, err := macHoldKey(key); err == nil {
			release[k] = code
		}
		if _, flag, err := macHoldKey(key); err == nil {
			m.heldFlags &^= flag
		}
	}
	flags := m.heldFlags
	m.mu.Unlock()
	var firstErr error
	for k, code := range release {
		_, flag, _ := macHoldKey(k)
		if _, err := m.jxa(ctx, jxaHold, strconv.Itoa(code), strconv.Itoa(flags), "0", strconv.FormatBool(flag != 0)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *MacDriver) flags() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.heldFlags
}

// OpenApp opens an app by name ("Calculator", "safari", "les réglages").
func (m *MacDriver) OpenApp(ctx context.Context, target string) error {
	name := macAppName(target)
	if name == "" {
		return errors.New("empty application target")
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid application name %q", target)
	}
	_, err := m.run(ctx, "open", "-a", name)
	if err != nil {
		return fmt.Errorf("could not open %q: no app with that name", name)
	}
	return nil
}

// OpenURL opens an allowlisted URL in the default browser.
func (m *MacDriver) OpenURL(ctx context.Context, rawURL string) error {
	if strings.HasPrefix(strings.TrimSpace(rawURL), "-") {
		return fmt.Errorf("invalid URL")
	}
	_, err := m.run(ctx, "open", rawURL)
	return err
}

// CursorPosition reports the pointer in screenshot pixels.
func (m *MacDriver) CursorPosition(ctx context.Context) (Point, error) {
	in, err := m.info(ctx)
	if err != nil {
		return Point{}, err
	}
	s := m.pixelScale()
	return Point{X: int(math.Round(in.X * s)), Y: int(math.Round(in.Y * s))}, nil
}

// MissingPermissions names the macOS privacy permissions that are not
// granted yet to the app that runs Actilo.
func (m *MacDriver) MissingPermissions(ctx context.Context) []string {
	out, err := m.jxa(ctx, jxaPermissions)
	if err != nil {
		return nil
	}
	var p struct {
		Screen bool `json:"screen"`
		Access bool `json:"access"`
	}
	if json.Unmarshal(bytes.TrimSpace(out), &p) != nil {
		return nil
	}
	var missing []string
	if !p.Screen {
		missing = append(missing, "Screen Recording")
	}
	if !p.Access {
		missing = append(missing, "Accessibility")
	}
	return missing
}

// AddOverlay registers an overlay shape for the pill and dashboard.
func (m *MacDriver) AddOverlay(_ context.Context, shape OverlayShape) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	shape.CreatedAt = time.Now()
	if shape.ID != "" {
		kept := m.overlays[:0]
		for _, o := range m.overlays {
			if o.ID != shape.ID {
				kept = append(kept, o)
			}
		}
		m.overlays = kept
	}
	m.overlays = append(m.overlays, shape)
	return nil
}

// ClearOverlays clears one or all overlay shapes.
func (m *MacDriver) ClearOverlays(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(id) == "" {
		m.overlays = nil
		return nil
	}
	kept := m.overlays[:0]
	for _, o := range m.overlays {
		if o.ID != id {
			kept = append(kept, o)
		}
	}
	m.overlays = kept
	return nil
}

// Overlays returns the active overlay shapes.
func (m *MacDriver) Overlays() []OverlayShape {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]OverlayShape, len(m.overlays))
	copy(out, m.overlays)
	return out
}

// jxa runs a JavaScript for Automation script. Values travel as arguments,
// never inside the script text, so typed text cannot change the script.
// The fixed first argument stops osascript from reading a value that starts
// with "-" as one of its own options.
func (m *MacDriver) jxa(ctx context.Context, script string, args ...string) ([]byte, error) {
	full := append([]string{"-l", "JavaScript", "-e", script, "actilo"}, args...)
	return m.run(ctx, "osascript", full...)
}

// runQuiet runs a command. Its error names the program, not the arguments,
// because the arguments can hold text the user typed.
func runQuiet(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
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

// The scripts below run in osascript's JavaScript. Each one reads its values
// from argv (argv[0] is the fixed "actilo" token) and returns a string.

const jxaCG = `ObjC.import('CoreGraphics');
function post(e){ $.CGEventPost(0, e); }
function mev(t, x, y, b, clicks, flags){
  var e = $.CGEventCreateMouseEvent(null, t, {x: x, y: y}, b);
  if (clicks) { $.CGEventSetIntegerValueField(e, 1, clicks); }
  if (flags) { $.CGEventSetFlags(e, flags); }
  post(e);
}
function cur(){ var p = $.CGEventGetLocation($.CGEventCreate(null)); return {x: p.x, y: p.y}; }
`

const jxaInfo = `ObjC.import('CoreGraphics'); ObjC.import('AppKit');
function run(){
  var p = $.CGEventGetLocation($.CGEventCreate(null));
  var b = $.CGDisplayBounds($.CGMainDisplayID());
  var name = '', pid = -1, title = '';
  try { var app = $.NSWorkspace.sharedWorkspace.frontmostApplication; name = ObjC.unwrap(app.localizedName) || ''; pid = app.processIdentifier; } catch (e) {}
  try {
    var list = ObjC.deepUnwrap(ObjC.castRefToObject($.CGWindowListCopyWindowInfo(17, 0))) || [];
    for (var i = 0; i < list.length; i++) {
      var w = list[i];
      if (w.kCGWindowOwnerPID === pid && w.kCGWindowLayer === 0 && w.kCGWindowName) { title = w.kCGWindowName; break; }
    }
  } catch (e) {}
  return JSON.stringify({x: p.x, y: p.y, w: b.size.width, h: b.size.height, app: name, title: title});
}`

const jxaMove = jxaCG + `function run(a){ a = a.slice(1);
  var x = +a[0], y = +a[1], n = Math.max(1, +a[2]), f = +a[3], s = cur();
  for (var i = 1; i <= n; i++) {
    mev(5, s.x + (x - s.x) * i / n, s.y + (y - s.y) * i / n, 0, 0, f);
    if (i < n) { delay(0.012); }
  }
  return '';
}`

const jxaClick = jxaCG + `function run(a){ a = a.slice(1);
  var x = +a[0], y = +a[1], b = +a[2], d = +a[3], u = +a[4], n = +a[5], f = +a[6];
  mev(5, x, y, 0, 0, f); delay(0.03);
  for (var i = 1; i <= n; i++) { mev(d, x, y, b, i, f); mev(u, x, y, b, i, f); if (i < n) { delay(0.04); } }
  return '';
}`

const jxaDrag = jxaCG + `function run(a){ a = a.slice(1);
  var x1 = +a[0], y1 = +a[1], x2 = +a[2], y2 = +a[3], b = +a[4], d = +a[5], u = +a[6], g = +a[7], f = +a[8];
  mev(5, x1, y1, 0, 0, f); delay(0.05);
  mev(d, x1, y1, b, 1, f); delay(0.08);
  for (var i = 1; i <= 12; i++) { mev(g, x1 + (x2 - x1) * i / 12, y1 + (y2 - y1) * i / 12, b, 0, f); delay(0.015); }
  mev(u, x2, y2, b, 1, f);
  return '';
}`

const jxaScroll = jxaCG + `function run(a){ a = a.slice(1);
  var x = +a[0], y = +a[1], dy = +a[2], dx = +a[3], n = +a[4], at = a[5] === '1';
  if (at) { mev(5, x, y, 0, 0, 0); delay(0.03); }
  for (var i = 0; i < n; i++) {
    var e = null;
    try { e = $.CGEventCreateScrollWheelEvent(null, 1, 2, dy, dx); } catch (err) { e = null; }
    if (!e) {
      e = $.CGEventCreate(null);
      $.CGEventSetType(e, 22);
      $.CGEventSetIntegerValueField(e, 11, dy);
      $.CGEventSetIntegerValueField(e, 12, dx);
    }
    if (at) { $.CGEventSetLocation(e, {x: x, y: y}); }
    post(e); delay(0.02);
  }
  return '';
}`

const jxaType = `ObjC.import('AppKit');
function run(a){ a = a.slice(1);
  var pb = $.NSPasteboard.generalPasteboard;
  var prev = ObjC.unwrap(pb.stringForType($.NSPasteboardTypeString));
  pb.clearContents;
  pb.setStringForType($(a[0]), $.NSPasteboardTypeString);
  delay(0.05);
  Application('System Events').keystroke('v', {using: 'command down'});
  delay(0.3);
  pb.clearContents;
  if (typeof prev === 'string') { pb.setStringForType($(prev), $.NSPasteboardTypeString); }
  return '';
}`

const jxaKeys = `function run(a){ a = a.slice(1);
  var se = Application('System Events'), ch = a[0], code = +a[1], n = +a[2], mods = a.slice(3);
  for (var i = 0; i < n; i++) {
    if (ch !== '') {
      if (mods.length) { se.keystroke(ch, {using: mods}); } else { se.keystroke(ch); }
    } else {
      if (mods.length) { se.keyCode(code, {using: mods}); } else { se.keyCode(code); }
    }
    if (i < n - 1) { delay(0.04); }
  }
  return '';
}`

const jxaHold = jxaCG + `function run(a){ a = a.slice(1);
  var code = +a[0], flags = +a[1], down = a[2] === '1', modifier = a[3] === 'true';
  var e = $.CGEventCreateKeyboardEvent(null, code, down);
  if (modifier) { $.CGEventSetType(e, 12); }
  $.CGEventSetFlags(e, flags);
  post(e);
  return '';
}`

const jxaPermissions = `ObjC.import('CoreGraphics'); ObjC.import('ApplicationServices');
function run(){
  var s = true, a = true;
  try { s = !!$.CGPreflightScreenCaptureAccess(); } catch (e) {}
  try { a = !!$.AXIsProcessTrusted(); } catch (e) {}
  return JSON.stringify({screen: s, access: a});
}`

// jxaElements walks the frontmost window breadth first, reading each level's
// properties in one Apple event per property, and keeps controls a user can act
// on. It stops in time and then says that the list is only a part. So does an
// empty web page: browsers fill it only when accessibility is on for them.
const jxaElements = `function run(a){ a = a.slice(1);
  var maxN = +a[0], maxD = +a[1], end = Date.now() + (+a[2]), partial = false;
  function done(state, els){ return JSON.stringify({state: state, els: els}); }
  var keep = {AXButton:1, AXTextField:1, AXTextArea:1, AXSecureTextField:1, AXSearchField:1, AXCheckBox:1,
    AXRadioButton:1, AXPopUpButton:1, AXMenuButton:1, AXLink:1, AXComboBox:1, AXSlider:1, AXMenuItem:1,
    AXDisclosureTriangle:1, AXTab:1, AXIncrementor:1, AXCell:1, AXMenuBarItem:1};
  function get(c, f){ try { return c[f]() || []; } catch (e) { return []; } }
  var se = Application('System Events');
  var procs = se.applicationProcesses.whose({frontmost: true});
  if (procs.length === 0) { return done('none', []); }
  var wins = procs[0].windows;
  if (wins.length === 0) { return done('none', []); }
  var out = [], level = [{el: wins[0], web: false}];
  for (var d = 0; level.length; d++) {
    if (d >= maxD) { partial = true; break; }
    var next = [];
    for (var i = 0; i < level.length; i++) {
      if (out.length >= maxN || Date.now() > end) { return done('partial', out); }
      var kids = level[i].el.uiElements;
      var roles;
      try { roles = kids.role() || []; } catch (e) { partial = true; continue; }
      if (!roles.length) { partial = partial || level[i].web; continue; }
      var names = get(kids, 'name'), descs = get(kids, 'description'), pos = get(kids, 'position'), sz = get(kids, 'size'), subs = get(kids, 'subrole');
      for (var j = 0; j < roles.length; j++) {
        if (keep[roles[j]]) {
          if (!pos[j] || !sz[j] || out.length >= maxN) { partial = true; continue; }
          out.push({role: roles[j], sub: subs[j] || '', label: names[j] || descs[j] || '', x: pos[j][0], y: pos[j][1], w: sz[j][0], h: sz[j][1]});
        }
        if (next.length < 2000) { next.push({el: kids[j], web: roles[j] === 'AXWebArea'}); } else { partial = true; }
      }
    }
    level = next;
  }
  return done(partial ? 'partial' : 'ok', out);
}`
