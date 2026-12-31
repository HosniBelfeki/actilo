//go:build linux

package driver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// fakePortal is a desktop portal on a private bus. It answers the way GNOME
// and KDE do, and writes down what it was asked.
type fakePortal struct {
	conn *dbus.Conn

	mu       sync.Mutex
	starts   int           // how often the dialog was shown
	answer   uint32        // 0 yes, 1 no
	think    time.Duration // how long the user reads the dialog
	devices  uint32
	tokens   []string // restore tokens that were given
	events   []string
	session  dbus.ObjectPath
	shotFile string
	fail     string // a notify method that fails
	pipes    []*os.File
	writing  map[uint32]*os.File // clipboard transfers that are not done
	noClip   bool                // the user did not allow the clipboard
	clip     string              // what another app put on the clipboard, "" for nothing
	deaf     bool                // the app in front does not paste
	history  bool                // a clipboard history reads all new text
	mine     bool                // Actilo owns the clipboard
	serial   uint32
	crashes  int      // how often an empty clipboard was read, which stops GNOME's portal
	restart  bool     // the portal was restarted and forgot the session
	pasted   []string // what the app in front read
	read     []string // what the clipboard history read
}

func (f *fakePortal) respond(sender dbus.Sender, opts map[string]dbus.Variant, wait time.Duration, code uint32, res map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	token, _ := opts["handle_token"].Value().(string)
	path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_") + "/" + token)
	if res == nil {
		res = map[string]dbus.Variant{}
	}
	go func() {
		time.Sleep(wait)
		_ = f.conn.Emit(path, portalRequest+".Response", code, res)
	}()
	return path, nil
}

type fakeRemote struct{ *fakePortal }

func (f fakeRemote) CreateSession(sender dbus.Sender, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	token, _ := opts["session_handle_token"].Value().(string)
	f.mu.Lock()
	f.session = dbus.ObjectPath("/org/freedesktop/portal/desktop/session/x/" + token)
	s := string(f.session)
	f.mu.Unlock()
	return f.respond(sender, opts, 0, 0, map[string]dbus.Variant{"session_handle": dbus.MakeVariant(s)})
}

func (f fakeRemote) SelectDevices(sender dbus.Sender, _ dbus.ObjectPath, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	token, _ := opts["restore_token"].Value().(string)
	f.mu.Lock()
	f.tokens = append(f.tokens, token)
	f.mu.Unlock()
	return f.respond(sender, opts, 0, 0, nil)
}

func (f fakeRemote) Start(sender dbus.Sender, _ dbus.ObjectPath, _ string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	f.restart = false
	if f.clip != "" {
		defer func(session dbus.ObjectPath) {
			think := f.think
			go func() {
				time.Sleep(think)
				type list struct{ Kinds []string } // as GNOME 46 sends it
				_ = f.conn.Emit(portalPath, portalClipboard+".SelectionOwnerChanged", session, map[string]dbus.Variant{
					"mime_types": dbus.MakeVariant(list{[]string{"text/html", "UTF8_STRING"}}), "session_is_owner": dbus.MakeVariant(false),
				})
			}()
		}(f.session)
	}
	type stream struct {
		Node  uint32
		Props map[string]dbus.Variant
	}
	return f.respond(sender, opts, f.think, f.answer, map[string]dbus.Variant{
		"devices": dbus.MakeVariant(f.devices),

		"clipboard_enabled": dbus.MakeVariant(!f.noClip),
		"restore_token":     dbus.MakeVariant(fmt.Sprintf("token-%d", f.starts)),
		"streams":           dbus.MakeVariant([]stream{{42, map[string]dbus.Variant{"size": dbus.MakeVariant(struct{ W, H int32 }{1600, 900})}}}),
	})
}

func (f fakeRemote) note(method string, args ...any) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.restart {
		return dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", []any{"Invalid session"})
	}
	if f.fail == method {
		return dbus.MakeFailedError(errors.New("refused"))
	}
	f.events = append(f.events, method+strings.TrimSuffix(fmt.Sprintln(append([]any{""}, args...)...), "\n"))
	return nil
}

type opts = map[string]dbus.Variant

func (f fakeRemote) NotifyPointerMotionAbsolute(_ dbus.ObjectPath, _ opts, stream uint32, x, y float64) *dbus.Error {
	return f.note("move", stream, x, y)
}
func (f fakeRemote) NotifyPointerButton(_ dbus.ObjectPath, _ opts, button int32, state uint32) *dbus.Error {
	return f.note("button", button, state)
}
func (f fakeRemote) NotifyPointerAxisDiscrete(_ dbus.ObjectPath, _ opts, axis uint32, steps int32) *dbus.Error {
	return f.note("wheel", axis, steps)
}
func (f fakeRemote) NotifyKeyboardKeysym(_ dbus.ObjectPath, _ opts, sym int32, state uint32) *dbus.Error {
	f.mu.Lock()
	paste := sym == 'v' && state == 1 && f.mine && !f.deaf
	f.mu.Unlock()
	if paste {
		f.ask(1) // the app in front
	}
	return f.note("key", fmt.Sprintf("%#x", sym), state)
}

// ask lets an app read the clipboard. Odd serials are the app in front.
func (f *fakePortal) ask(odd uint32) {
	f.mu.Lock()
	f.serial += 2
	serial := f.serial | odd
	session := f.session
	f.mu.Unlock()
	_ = f.conn.Emit(portalPath, portalClipboard+".SelectionTransfer", session, "text/plain;charset=utf-8", serial)
}

type fakeClipboard struct{ *fakePortal }

func (f fakeClipboard) RequestClipboard(dbus.ObjectPath, opts) *dbus.Error { return nil }

func (f fakeClipboard) SetSelection(dbus.ObjectPath, opts) *dbus.Error {
	f.mu.Lock()
	f.mine = true
	history := f.history
	f.mu.Unlock()
	if history {
		f.ask(0)
	}
	return nil
}

func (f fakeClipboard) SelectionRead(_ dbus.ObjectPath, kind string) (dbus.UnixFD, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.clip == "" || kind != "UTF8_STRING" {
		f.crashes++
		return 0, dbus.MakeFailedError(errors.New("nothing there"))
	}
	r, w, err := os.Pipe()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	_, _ = w.WriteString(f.clip)
	_ = w.Close()
	f.pipes = append(f.pipes, r)
	return dbus.UnixFD(r.Fd()), nil
}

func (f fakeClipboard) SelectionWrite(_ dbus.ObjectPath, serial uint32) (dbus.UnixFD, *dbus.Error) {
	r, w, err := os.Pipe()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	fd := w.Fd()
	f.set(func() { f.writing[serial] = w })
	go func() {
		b, _ := io.ReadAll(r)
		_ = r.Close()
		f.set(func() {
			if serial%2 == 1 {
				f.pasted = append(f.pasted, string(b))
			} else {
				f.read = append(f.read, string(b))
			}
		})
	}()
	return dbus.UnixFD(fd), nil
}

func (f fakeClipboard) SelectionWriteDone(_ dbus.ObjectPath, serial uint32, _ bool) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if w := f.writing[serial]; w != nil {
		_ = w.Close()
		delete(f.writing, serial)
	}
	return nil
}

type fakeCast struct{ *fakePortal }

func (f fakeCast) SelectSources(sender dbus.Sender, _ dbus.ObjectPath, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return f.respond(sender, opts, 0, 0, nil)
}

func (f fakeCast) OpenPipeWireRemote(dbus.ObjectPath, map[string]dbus.Variant) (dbus.UnixFD, *dbus.Error) {
	r, w, err := os.Pipe()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	_, _ = w.WriteString("the picture stream\n")
	_ = w.Close()
	f.set(func() { f.pipes = append(f.pipes, r) })
	return dbus.UnixFD(r.Fd()), nil
}

type fakeShot struct{ *fakePortal }

func (f fakeShot) Screenshot(sender dbus.Sender, _ string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.respond(sender, opts, 0, 0, map[string]dbus.Variant{"uri": dbus.MakeVariant("file://" + f.shotFile)})
}

type fakeProps struct{}

func (fakeProps) Get(string, string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant(uint32(2)), nil
}

func (f *fakePortal) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// asked is how often the dialog was shown.
func (f *fakePortal) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts
}

func (f *fakePortal) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.events
	f.events = nil
	return out
}

func fakeWayland(t *testing.T) (*fakePortal, func() *WaylandDriver) {
	t.Helper()
	addr := privateBus(t)
	conn, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakePortal{conn: conn, devices: 3, writing: map[uint32]*os.File{}}
	t.Cleanup(func() {
		_ = conn.Close()
		f.set(func() {
			for _, r := range f.pipes {
				_ = r.Close()
			}
		})
	})
	for iface, v := range map[string]any{portalRemote: fakeRemote{f}, portalCast: fakeCast{f}, portalShot: fakeShot{f}, portalClipboard: fakeClipboard{f}, "org.freedesktop.DBus.Properties": fakeProps{}} {
		if err := conn.Export(v, portalPath, iface); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.RequestName(portalName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	t.Setenv("ACTILO_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // no GStreamer
	return f, func() *WaylandDriver {
		d, err := newWayland(config.Config{})
		if err != nil {
			t.Fatal(err)
		}
		w := d.(*WaylandDriver)
		t.Cleanup(func() { _ = w.portal.conn.Close() })
		return w
	}
}

func TestWaylandAsksOnce(t *testing.T) {
	f, start := fakeWayland(t)
	f.set(func() { f.think = 150 * time.Millisecond })
	d := start()
	if f.asked() != 0 {
		t.Error("asked before anything was done")
	}

	// One caller gives up while the user reads. The others get the answer.
	short, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := d.Context(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error of the caller that gave up = %v", err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dc, err := d.Context(context.Background())
			if err != nil || dc.ScreenWidth != 1600 || dc.ScreenHeight != 900 {
				t.Errorf("context = %+v, %v", dc, err)
			}
		}()
	}
	wg.Wait()
	if n := f.asked(); n != 1 {
		t.Errorf("asked %d times, want once", n)
	}

	// The permission is kept for the next start, for this user only.
	st, err := os.Stat(d.portal.tokenFile)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("token file: %v, %v", st, err)
	}
	if _, err := start().Context(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.set(func() {
		if want := []string{"", "token-1"}; !reflect.DeepEqual(f.tokens, want) {
			t.Errorf("restore tokens = %q, want %q", f.tokens, want)
		}
	})
}

func TestWaylandNoMeansNo(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(*fakePortal)
		want error
	}{
		"refused":                {func(f *fakePortal) { f.answer = 1 }, errPortalDenied},
		"could not start":        {func(f *fakePortal) { f.answer = 2 }, errPortalFailed},
		"screen without control": {func(f *fakePortal) { f.devices = 0 }, errPortalDenied},
	} {
		t.Run(name, func(t *testing.T) {
			f, start := fakeWayland(t)
			f.set(func() { c.set(f) })
			d := start()
			ctx := context.Background()
			for range 3 {
				if err := d.Click(ctx, 10, 10, "left", 1); !errors.Is(err, c.want) {
					t.Errorf("error = %v, want %v", err, c.want)
				}
				if _, err := d.Capture(ctx); !errors.Is(err, c.want) {
					t.Errorf("error = %v, want %v", err, c.want)
				}
			}
			if n, ev := f.asked(), f.taken(); n != 1 || len(ev) != 0 {
				t.Errorf("asked %d times, events %v", n, ev)
			}
			if _, err := os.Stat(d.portal.tokenFile); err == nil {
				t.Error("a permission was kept")
			}
		})
	}
}

func TestWaylandStopsWhenTheUserEndsSharing(t *testing.T) {
	f, start := fakeWayland(t)
	d := start()
	ctx := context.Background()
	if err := d.TypeText(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	f.taken()
	var session dbus.ObjectPath
	f.set(func() { session = f.session })
	if err := f.conn.Emit(session, portalSession+".Closed", map[string]dbus.Variant{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if w, _ := d.portal.size(); w == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := d.TypeText(ctx, "b"); !errors.Is(err, errPortalClosed) {
		t.Errorf("error = %v, want %v", err, errPortalClosed)
	}
	if n, ev := f.asked(), f.taken(); len(ev) != 0 || n != 1 {
		t.Errorf("events %v, asked %d times", ev, n)
	}
	if _, err := os.Stat(d.portal.tokenFile); err == nil {
		t.Error("the permission was kept after the user ended it")
	}
}

func TestWaylandInput(t *testing.T) {
	f, start := fakeWayland(t)
	f.set(func() { f.noClip = true })
	d := start()
	ctx := context.Background()
	for _, c := range []struct {
		name string
		do   func() error
		want []string
	}{
		{"click", func() error { return d.Click(ctx, 800, 450, "left", 1) }, []string{"move 42 800 450", "button 272 1", "button 272 0"}},
		{"outside the monitor", func() error { return d.MoveMouse(ctx, 5000, -5, "fast") }, []string{"move 42 1599 0"}},
		{"double right click", func() error { return d.Click(ctx, 1, 2, "right", 2) }, []string{"move 42 1 2", "button 273 1", "button 273 0", "button 273 1", "button 273 0"}},
		{"scroll up", func() error { return d.Scroll(ctx, 0, 0, "up", 2) }, []string{"wheel 0 -1", "wheel 0 -1"}},
		{"scroll right", func() error { return d.Scroll(ctx, 5, 6, "right", 1) }, []string{"move 42 5 6", "wheel 1 1"}},
		{"type", func() error { return d.TypeText(ctx, "Aé€\r\n\x00") }, []string{"key 0x41 1", "key 0x41 0", "key 0xe9 1", "key 0xe9 0", "key 0x10020ac 1", "key 0x10020ac 0", "key 0xff0d 1", "key 0xff0d 0"}},
		{"chord", func() error { return d.PressKey(ctx, "ctrl+shift+T", 1) }, []string{"key 0xffe3 1", "key 0xffe1 1", "key 0x74 1", "key 0x74 0", "key 0xffe1 0", "key 0xffe3 0"}},
		{"hold and release", func() error {
			return errors.Join(d.HoldKey(ctx, "ctrl"), d.HoldKey(ctx, "alt"), d.ReleaseKeys(ctx, "ctrl"), d.ReleaseKeys(ctx, ""), d.ReleaseKeys(ctx, ""))
		}, []string{"key 0xffe3 1", "key 0xffe9 1", "key 0xffe3 0", "key 0xffe9 0"}},
	} {
		if err := c.do(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if got := f.taken(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\ngot  %q\nwant %q", c.name, got, c.want)
		}
	}
	if err := d.PressKey(ctx, "ctrl+nonsense", 1); err == nil || len(f.taken()) != 0 {
		t.Errorf("an unknown key: error %v", err)
	}
	if _, err := d.CursorPosition(ctx); err == nil {
		t.Error("claims to know where the user's pointer is")
	}
}

func TestWaylandWritesWhatTheKeyboardLacks(t *testing.T) {
	const ctrlV = "key 0xffe3 1 key 0x76 1 key 0x76 0 key 0xffe3 0"
	for _, history := range []bool{false, true} {
		t.Run(fmt.Sprintf("history %v", history), func(t *testing.T) {
			f, start := fakeWayland(t)
			f.set(func() { f.clip, f.history = "what the user copied", history })
			d := start()
			ctx := context.Background()
			if err := d.TypeText(ctx, "ok\nمرحبا é €"); err != nil {
				t.Fatal(err)
			}
			want := "key 0x6f 1 key 0x6f 0 key 0x6b 1 key 0x6b 0 key 0xff0d 1 key 0xff0d 0 " + ctrlV
			if got := strings.Join(f.taken(), " "); got != want {
				t.Errorf("keys:\ngot  %s\nwant %s", got, want)
			}
			// What the user had copied is back, and the app never saw it.
			if err := d.PressKey(ctx, "ctrl+v", 1); err != nil {
				t.Fatal(err)
			}
			both := []string{"مرحبا é €", "what the user copied"}
			for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				done := false
				f.set(func() { done = len(f.pasted) >= len(both) })
				if done {
					break
				}
			}
			f.set(func() {
				if !reflect.DeepEqual(f.pasted, both) {
					t.Errorf("pasted %q, want %q", f.pasted, both)
				}
			})
		})
	}
}

func TestWaylandSaysWhenNothingWasPasted(t *testing.T) {
	f, start := fakeWayland(t)
	f.set(func() { f.deaf, f.history = true, true })
	err := start().TypeText(context.Background(), "sécret")
	if err == nil || strings.Contains(err.Error(), "sécret") {
		t.Errorf("error = %v", err)
	}
	f.set(func() {
		if f.crashes != 0 {
			t.Error("read an empty clipboard, which stops the portal of GNOME 46")
		}
	})
}

func TestWaylandComesBackAfterThePortalStopped(t *testing.T) {
	f, start := fakeWayland(t)
	d := start()
	ctx := context.Background()
	if err := d.Click(ctx, 1, 1, "left", 1); err != nil {
		t.Fatal(err)
	}
	f.taken()
	f.set(func() { f.restart = true })
	if err := d.Click(ctx, 2, 2, "left", 1); err == nil {
		t.Error("a click that did not arrive reported no error")
	}
	if ev := f.taken(); len(ev) != 0 {
		t.Errorf("events after the stop: %q", ev)
	}
	if err := d.Click(ctx, 3, 3, "left", 1); err != nil {
		t.Errorf("after the restart: %v", err)
	}
	if got, want := f.taken(), []string{"move 42 3 3", "button 272 1", "button 272 0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	f.set(func() {
		if want := []string{"", "token-1"}; !reflect.DeepEqual(f.tokens, want) {
			t.Errorf("restore tokens = %q, want %q", f.tokens, want)
		}
	})
}

// The backend of KDE forgets the session when it stops, and takes clicks for it
// without an error.
func TestWaylandNoticesThatTheBackendStopped(t *testing.T) {
	f, start := fakeWayland(t)
	const name = portalBackend + ".kde"
	if _, err := f.conn.RequestName(name, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	d := start()
	ctx := context.Background()
	if err := d.Click(ctx, 1, 1, "left", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.conn.ReleaseName(name); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if w, _ := d.portal.size(); w == 0 {
			break
		}
	}
	if err := d.Click(ctx, 2, 2, "left", 1); err != nil {
		t.Errorf("after the restart: %v", err)
	}
	if n := f.asked(); n != 2 {
		t.Errorf("%d sessions, want a second one", n)
	}
	if _, err := os.Stat(d.portal.tokenFile); err != nil {
		t.Error("the permission was lost, although nobody ended the sharing")
	}
}

func TestTextKind(t *testing.T) {
	for _, c := range []struct {
		list any
		want string
	}{
		{[]string{"text/html", "text/plain"}, "text/plain"},
		{[]any{[]string{"UTF8_STRING", "text/plain;charset=utf-8"}}, "text/plain;charset=utf-8"},
		{[]string{"image/png"}, ""}, {[]string{}, ""}, {nil, ""}, {[]any{}, ""},
	} {
		if got := textKind(c.list); got != c.want {
			t.Errorf("textKind(%v) = %q, want %q", c.list, got, c.want)
		}
	}
}

// only returns the events of one kind.
func only(kind string, events []string) []string {
	var out []string
	for _, e := range events {
		if strings.HasPrefix(e, kind+" ") {
			out = append(out, e)
		}
	}
	return out
}

func TestWaylandReleasesWhatItPressed(t *testing.T) {
	f, start := fakeWayland(t)
	d := start()
	if err := d.MoveMouse(context.Background(), 10, 10, "fast"); err != nil {
		t.Fatal(err)
	}
	f.taken()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := d.Drag(ctx, 10, 10, 900, 800, "left"); err == nil {
		t.Error("a stopped drag reported no error")
	}
	// The simulated portal answers calls side by side, so a last move can be
	// written down after the release. Only the button events count here.
	if ev, want := only("button", f.taken()), []string{"button 272 1", "button 272 0"}; !reflect.DeepEqual(ev, want) {
		t.Errorf("button events = %q, want %q", ev, want)
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	if err := d.TypeText(stopped, "secret words"); err == nil || strings.Contains(err.Error(), "secret") || len(only("key", f.taken())) != 0 {
		t.Errorf("typing after a stop: %v", err)
	}
	f.set(func() { f.fail = "key" })
	if err := d.TypeText(context.Background(), "secret"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %v", err)
	}
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWaylandScreenshot(t *testing.T) {
	f, start := fakeWayland(t)
	d := start()
	file := filepath.Join(t.TempDir(), "Screenshot.png")
	f.set(func() { f.shotFile = file })
	write := func(w, h int) {
		if err := os.WriteFile(file, testPNG(t, w, h), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(3200, 1800) // the same monitor at a scale of 200%
	img, err := d.Capture(context.Background())
	if err != nil || img.Bounds().Dx() != 3200 {
		t.Fatalf("capture: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("the screenshot file was left behind")
	}
	write(3200, 900) // two monitors side by side
	if _, err := d.Capture(context.Background()); err == nil {
		t.Error("a picture of two monitors was taken for one")
	}
	write(1600, 900)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Capture(context.Background()); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Error("an older file was removed")
	}
}

// The real GStreamer needs a real desktop. This stand-in checks the way it is
// started: the stream arrives as file descriptor 3, and the picture on stdout.
func TestWaylandPictureStream(t *testing.T) {
	_, start := fakeWayland(t)
	d := start()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "frame.png"), testPNG(t, 1600, 900), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nread line <&3\n[ \"$line\" = 'the picture stream' ] || exit 1\ncase \"$*\" in *path=42*) ;; *) exit 1;; esac\nexec /bin/cat '" + dir + "/frame.png'\n"
	if err := os.WriteFile(filepath.Join(dir, "gst-launch-1.0"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for range 2 {
		if img, err := d.Capture(context.Background()); err != nil || img.Bounds().Dx() != 1600 || d.noStream {
			t.Fatalf("capture: %v, stream given up: %v", err, d.noStream)
		}
	}
}

func TestWaylandNeedsAPortal(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", privateBus(t))
	if _, err := newWayland(config.Config{}); err == nil || !strings.Contains(err.Error(), "GNOME") {
		t.Errorf("error = %v", err)
	}
}

func TestWaylandControls(t *testing.T) {
	win := &fakeNode{role: "frame", name: "Mail", states: front, box: [4]int32{0, 0, 700, 500}}
	send := &fakeNode{role: "push button", name: "Send", states: showing, box: [4]int32{100, 200, 80, 30}, actions: []string{"focus", "Press"}}
	field := &fakeNode{role: "entry", name: "To", states: showing, box: [4]int32{100, 100, 200, 30}, actions: []string{"activate"}}
	odd := &fakeNode{role: "list item", name: "Row", states: showing, box: [4]int32{100, 300, 200, 30}, actions: []string{"delete row"}}
	apps := fakeDesktop(t, win, send, field, odd)
	_, start := fakeWayland(t)
	d := start()
	d.tree.conn = apps.conn
	ctx := context.Background()
	if dc, err := d.Context(ctx); err != nil || dc.ActiveWindow != "Mail" {
		t.Fatalf("context = %+v, %v", dc, err)
	}

	els, err := d.Elements(ctx, true)
	if !errors.Is(err, ErrControlsPartial) || len(els) != 3 {
		t.Fatalf("elements = %+v, %v", els, err)
	}
	byName := map[string]Element{}
	for _, e := range els {
		if !e.NoPosition || e.X != 0 || e.Width != 0 {
			t.Errorf("a position was made up: %+v", e)
		}
		byName[e.Label] = e
	}
	if err, did := ClickElement(ctx, d, byName["Send"], 0, 0), send.done(); err != nil || did != "action 1" {
		t.Errorf("button: %v, did %q", err, did)
	}
	// The action of a text field sends the form, so it must not run.
	if err, did := ClickElement(ctx, d, byName["To"], 0, 0), field.done(); err != nil || did != "focus" {
		t.Errorf("field: %v, did %q", err, did)
	}
	if err, did := ClickElement(ctx, d, byName["Row"], 0, 0), odd.done(); err == nil || did != "" {
		t.Errorf("an unknown action ran: %v, did %q", err, did)
	}
	send.set(func() { send.name = "Delete everything" })
	if err, did := ClickElement(ctx, d, byName["Send"], 0, 0), send.done(); err == nil || did != "" {
		t.Errorf("a control that changed was clicked: %v, did %q", err, did)
	}

	// A window that fills the monitor starts at its corner.
	win.set(func() { win.box = [4]int32{0, 0, 1600, 900} })
	els, err = d.Elements(ctx, true)
	if err != nil || len(els) != 3 || els[0].NoPosition || els[0].X != 125 {
		t.Errorf("full screen: %+v, %v", els, err)
	}
}
