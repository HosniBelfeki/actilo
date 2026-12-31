//go:build linux

package driver

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/HosniBelfeki/actilo/internal/screen"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// TestWaylandOnARealDesktop controls the desktop it runs on. test/wayland/run.sh
// starts GNOME or KDE for it, with a window that writes down what happens.
func TestWaylandOnARealDesktop(t *testing.T) {
	out := os.Getenv("ACTILO_TEST_WAYLAND")
	if out == "" {
		t.Skip("run test/wayland/run.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	open := func() *WaylandDriver {
		d, err := newWayland(config.Config{})
		if err != nil {
			t.Fatal(err)
		}
		return d.(*WaylandDriver)
	}
	events := os.Getenv("ACTILO_TEST_EVENTS")
	// expect waits until the window has written a line.
	expect := func(line string) {
		t.Helper()
		var data []byte
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			data, _ = os.ReadFile(events)
			if strings.Contains("\n"+string(data), "\n"+line+"\n") {
				return
			}
		}
		t.Errorf("the window did not write %q. It wrote:\n%s", line, data)
	}
	forget := func() { _ = os.Truncate(events, 0) }

	d := open()
	dc, err := d.Context(ctx)
	if err != nil {
		t.Fatalf("permission: %v", err)
	}
	t.Logf("context: %+v", dc)

	for i := range 3 {
		begin := time.Now()
		img, err := d.Capture(ctx)
		if err != nil {
			t.Fatalf("capture: %v", err)
		}
		t.Logf("picture %d: %v in %s, through GStreamer: %v", i, img.Bounds(), time.Since(begin).Round(time.Millisecond), !d.noStream)
		if i == 0 {
			f, err := os.Create(filepath.Join(out, "screen.png"))
			if err != nil {
				t.Fatal(err)
			}
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}

	// A desktop without a screen has no keyboard either, until Actilo brings
	// one. Before that, no window can be the one in front.
	if err := errors.Join(d.MoveMouse(ctx, 640, 600, "fast"), d.PressKey(ctx, "shift", 1)); err != nil {
		t.Fatalf("first input: %v", err)
	}
	var els []Element
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if els, err = d.Elements(ctx, true); !errors.Is(err, ErrControlsUnread) {
			break
		}
	}
	t.Logf("controls: %v", err)
	named := map[string]Element{}
	for _, e := range els {
		t.Logf("  %+v", e)
		named[e.Label] = e
	}
	if err != nil {
		t.Errorf("the controls could not be read: %v", err)
		logWindows(ctx, t, &d.tree)
	}
	// Where the window has them, to go on when the controls were not read.
	rows := map[string]int{"Send": 97, "Delete account": 171, "Message": 245}
	at := func(name string) (int, int) {
		e, ok := named[name]
		if !ok || e.NoPosition {
			t.Errorf("no position for %q", name)
			return 640, rows[name]
		}
		return screen.MapNormalized(e.X, e.Y, dc.ScreenWidth, dc.ScreenHeight)
	}
	check := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}

	check("press through the app", d.clickElement(ctx, named["Send"]))
	expect("clicked Send")
	forget()

	x, y := at("Delete account")
	check("click", d.Click(ctx, x, y, "left", 1))
	expect("clicked Delete account")

	x, y = at("Message")
	check("click", d.Click(ctx, x, y, "left", 1))
	check("type", d.TypeText(ctx, "Hello World 123, é"))
	expect("text Hello World 123, é")
	check("select all", d.PressKey(ctx, "ctrl+a", 1))
	check("type", d.TypeText(ctx, "again"))
	expect("text again")
	check("enter", d.PressKey(ctx, "Return", 1))
	expect("sent again")
	check("select all", d.PressKey(ctx, "ctrl+a", 1))
	check("type", d.TypeText(ctx, "مرحبا €"))
	expect("text مرحبا €")

	// Which characters arrive without the clipboard is good to know, not a must.
	forget()
	if err := errors.Join(d.PressKey(ctx, "ctrl+a", 1), d.typeKeys(ctx, "é€م")); err == nil {
		time.Sleep(500 * time.Millisecond)
		data, _ := os.ReadFile(events)
		t.Logf("as keys only, é€م gives: %q", data)
	}

	forget()
	check("right click", d.Click(ctx, 640, 700, "right", 1))
	expect("down 3 640 700")
	expect("up 3 640 700")
	check("drag", d.Drag(ctx, 300, 650, 900, 720, "left"))
	expect("down 1 300 650")
	expect("up 1 900 720")
	check("scroll", d.Scroll(ctx, 640, 700, "down", 2))
	expect("scroll down")

	// The second start has the permission already, so nobody is asked.
	dialogs := func() int {
		data, _ := os.ReadFile(os.Getenv("ACTILO_TEST_DIALOGS"))
		return strings.Count(string(data), "--- dialog")
	}
	if n := dialogs(); n != 1 {
		t.Errorf("asked %d times on the first start, want once", n)
	}
	_ = d.portal.conn.Close()
	again := open()
	if _, err := again.Capture(ctx); err != nil {
		t.Errorf("second start: %v", err)
	}
	if n := dialogs(); n != 1 {
		t.Errorf("asked %d times after the second start, want once", n)
	}

	// The portal of the desktop stops, as after a crash or an update. The next
	// click must arrive, and nobody is asked again.
	stopBackend(t, again.portal.conn)
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if w, _ := again.portal.size(); w == 0 {
			break
		}
	}
	forget()
	x, y = at("Send")
	check("click after the portal stopped", again.Click(ctx, x, y, "left", 1))
	expect("clicked Send")
	if n := dialogs(); n != 1 {
		t.Errorf("asked %d times after the portal stopped, want once", n)
	}
}

func stopBackend(t *testing.T, conn *dbus.Conn) {
	for _, desktop := range []string{"gnome", "kde"} {
		var pid uint32
		if conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, portalBackend+"."+desktop).Store(&pid) == nil {
			t.Logf("stopping the portal of %s: %v", desktop, syscall.Kill(int(pid), syscall.SIGKILL))
			return
		}
	}
	t.Error("no portal to stop")
}

// logWindows writes every window that apps report, with its states.
func logWindows(ctx context.Context, t *testing.T, tree *atspiReader) {
	w, err := tree.walk(ctx)
	if err != nil {
		t.Log(err)
		return
	}
	apps, err := w.children(atspiRef{"org.a11y.atspi.Registry", atspiRoot})
	t.Logf("%d apps, %v", len(apps), err)
	for _, app := range apps {
		wins, err := w.children(app)
		t.Logf("  %s %q: %d windows, %v", app.Name, w.name(app), len(wins), err)
		for _, win := range wins {
			s := w.states(win)
			box, _ := w.extents(win)
			t.Logf("    %q active=%v showing=%v box=%v", w.name(win), has(s, stateActive), has(s, stateShowing), box)
		}
	}
}
