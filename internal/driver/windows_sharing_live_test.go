//go:build windows

package driver

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// A small app that writes down everything that happens to it.
const testAppSource = `
using System;
using System.Drawing;
using System.IO;
using System.Windows.Forms;

class TestApp : Form {
    static string log;
    static void Note(string s) { File.AppendAllText(log, s + "\n"); }

    TestApp(string title, Rectangle at, Color back) {
        Text = title; StartPosition = FormStartPosition.Manual; Bounds = at; BackColor = back;
        var menu = new MenuStrip(); var file = new ToolStripMenuItem("File"); var export = new ToolStripMenuItem("Export");
        export.Click += delegate { Note("export"); };
        var freeze = new ToolStripMenuItem("Freeze"); freeze.Click += delegate { Note("frozen"); System.Threading.Thread.Sleep(9000); Note("back"); };
        file.DropDownItems.Add(export); file.DropDownItems.Add(freeze); menu.Items.Add(file); Controls.Add(menu); MainMenuStrip = menu;
        var name = new TextBox { Location = new Point(30, 60), Width = 260, AccessibleName = "Customer" };
        name.TextChanged += delegate { Note("text " + name.Text); };
        var save = new Button { Text = "Save order", Location = new Point(30, 110), Size = new Size(140, 40) };
        save.Click += delegate { Note("saved"); };
        var gift = new CheckBox { Text = "Gift", Location = new Point(200, 115), Size = new Size(120, 30) };
        gift.CheckedChanged += delegate { Note("gift " + gift.Checked); };
        var canvas = new Panel { Location = new Point(30, 180), Size = new Size(300, 120), BackColor = Color.Orange };
        canvas.MouseDown += (s, e) => Note("canvas " + e.X + " " + e.Y);
        canvas.MouseWheel += (s, e) => Note("wheel " + e.Delta);
        canvas.MouseEnter += delegate { canvas.Focus(); };
        var send = new Button { Text = "Envoy\u00e9 \u0625\u0631\u0633\u0627\u0644", Location = new Point(330, 110), Size = new Size(140, 40) };
        send.Click += delegate { Note("sent"); };
        Controls.AddRange(new Control[] { name, save, gift, send, canvas });
        Activated += delegate { Note("activated"); };
        Deactivate += delegate { Note("deactivated"); };
        Shown += delegate { Activate(); name.Focus(); Note("ready"); };
    }

    [System.Runtime.InteropServices.DllImport("user32.dll")] static extern bool SetProcessDPIAware();

    [STAThread]
    static void Main(string[] a) {
        SetProcessDPIAware(); log = a[1];
        Application.Run(new TestApp(a[0], new Rectangle(int.Parse(a[2]), int.Parse(a[3]), int.Parse(a[4]), int.Parse(a[5])), Color.FromName(a[6])));
    }
}`

type testApp struct {
	t     *testing.T
	title string
	log   string
	hwnd  uintptr
	cmd   *exec.Cmd
}

func startTestApp(t *testing.T, exe, title string, at image.Rectangle, back string) *testApp {
	t.Helper()
	a := &testApp{t: t, title: title, log: filepath.Join(t.TempDir(), "log.txt")}
	n := strconv.Itoa
	a.cmd = exec.Command(exe, title, a.log, n(at.Min.X), n(at.Min.Y), n(at.Dx()), n(at.Dy()), back)
	if err := a.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.cmd.Process.Kill(); _ = a.cmd.Wait() })
	a.wants("ready")
	a.hwnd = findWindowByTitle(title)
	if a.hwnd == 0 {
		t.Fatalf("%s has no window", title)
	}
	return a
}

func (a *testApp) lines() string { b, _ := os.ReadFile(a.log); return string(b) }
func (a *testApp) clear()        { _ = os.WriteFile(a.log, nil, 0o600) }

func (a *testApp) wants(line string) {
	a.t.Helper()
	for range 60 {
		for _, l := range strings.Split(a.lines(), "\n") {
			if strings.TrimSpace(l) == line || strings.HasSuffix(line, "*") && strings.HasPrefix(l, strings.TrimSuffix(line, "*")) {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	a.t.Fatalf("%s did not get %q, only %q", a.title, line, a.lines())
}

// The agent works in one window while a person uses another one in front of
// it. It needs a desktop and nobody at the keyboard for half a minute:
//
//	ACTILO_LIVE_WINDOWS=1 go test -run TestLiveSharedDesktop ./internal/driver
func TestLiveSharedDesktop(t *testing.T) {
	if os.Getenv("ACTILO_LIVE_WINDOWS") != "1" {
		t.Skip("needs a real desktop")
	}
	dir := t.TempDir()
	src, exe := filepath.Join(dir, "app.cs"), filepath.Join(dir, "actilo-test-app.exe")
	if err := os.WriteFile(src, []byte(testAppSource), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(`C:\Windows\Microsoft.NET\Framework64\v4.0.30319\csc.exe`, "/nologo", "/target:winexe", "/out:"+exe, "/r:System.Windows.Forms.dll", "/r:System.Drawing.dll", src).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	d := NewWindowsDriver()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	if os.Getenv("ACTILO_LIVE_PRESENCE") == "1" {
		d.ShareDesktop("")
		d.StartPresence(ctx, 40)
	}
	work := startTestApp(t, exe, "Actilo test: agent", image.Rect(260, 200, 260+620, 200+420), "SteelBlue")
	user := startTestApp(t, exe, "Actilo test: you", image.Rect(160, 120, 160+900, 120+640), "WhiteSmoke")
	d.ShareDesktop("")
	if err := d.UseWindow(ctx, int64(work.hwnd)); err != nil {
		t.Fatal(err)
	}
	if err := waitForPause(ctx, userPatience); err != nil {
		t.Skip("somebody is using this computer")
	}
	activate(user.hwnd)
	home, _ := d.CursorPosition(ctx)
	untouched := func(step string) {
		t.Helper()
		if front, _, _ := procGetForegroundWindow.Call(); front != user.hwnd && front != work.hwnd {
			t.Skipf("%s: somebody went to %q, so there is nothing to compare", step, windowApp(front))
		}
		if front, _, _ := procGetForegroundWindow.Call(); front != user.hwnd {
			t.Errorf("%s: the person's window is not in front any more, but %q", step, windowTitle(front))
		}
		if cur, _ := d.CursorPosition(ctx); abs(cur.X-home.X) > 3 || abs(cur.Y-home.Y) > 3 {
			t.Errorf("%s: the mouse is at %v and was at %v", step, cur, home)
		}
	}
	list := func() []Element {
		t.Helper()
		elems, err := d.Elements(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		return elems
	}
	at := func(label string) (int, int) {
		t.Helper()
		elems := list()
		sw, sh := winScreenSize()
		for _, e := range elems {
			if e.Label == label {
				return (e.X*(sw-1) + 500) / 1000, (e.Y*(sh-1) + 500) / 1000
			}
		}
		t.Fatalf("no %q in %+v", label, elems)
		return 0, 0
	}
	click := func(label string) {
		t.Helper()
		x, y := at(label)
		if d.presence.running {
			d.SetPresence(PresenceView{Agent: "Test", State: PresenceWorking, Active: true, Caption: "Clicking " + label})
		}
		if err := d.Click(ctx, x, y, "left", 1); err != nil {
			t.Fatalf("click %s: %v", label, err)
		}
	}

	// The picture shows the covered window, and nothing of the person's.
	img, err := d.Capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[color.Color]int{}
	b, _ := windowBounds(work.hwnd)
	for y := 0; y < img.Bounds().Dy(); y += 6 {
		for x := 0; x < img.Bounds().Dx(); x += 6 {
			if (image.Point{X: x, Y: y}).In(b) {
				seen[img.At(x, y)]++
			} else if img.At(x, y) != (color.RGBA{38, 40, 44, 255}) {
				t.Fatalf("the person's screen shows at %d,%d", x, y)
			}
		}
	}
	if seen[color.RGBA{70, 130, 180, 255}] < 500 || seen[color.RGBA{255, 165, 0, 255}] < 200 {
		t.Fatalf("the agent's window is not in the picture: %d colors", len(seen))
	}

	// Buttons work without the mouse, and the person's window never loses the focus.
	user.clear()
	work.clear()
	click("Save order")
	work.wants("saved")
	untouched("first button")
	click("Gift")
	work.wants("gift True")
	click("Envoyé إرسال") // its name survives the way to the helper and back
	work.wants("sent")
	untouched("buttons")
	if got := user.lines(); got != "" {
		t.Errorf("the person's window noticed: %q", got)
	}

	// Typing borrows the focus and gives it back.
	click("Customer")
	if err := d.TypeText(ctx, "Zoë 42"); err != nil {
		t.Fatal(err)
	}
	work.wants("text Zoë 42")
	for _, keys := range []string{"end", "shift+home"} {
		if err := d.PressKey(ctx, keys, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.TypeText(ctx, "Sam"); err != nil {
		t.Fatal(err)
	}
	work.wants("text Sam")
	untouched("typing")
	if strings.Contains(user.lines(), "text") {
		t.Errorf("text went to the person's window: %q", user.lines())
	}

	// A menu stays open between two steps.
	click("File")
	click("Export")
	work.wants("export")
	time.Sleep(400 * time.Millisecond)
	untouched("menu")

	// A place without a control, and the wheel.
	if err := d.Click(ctx, b.Min.X+150, b.Min.Y+280, "left", 1); err != nil {
		t.Fatal(err)
	}
	work.wants("canvas *")
	if err := d.Scroll(ctx, b.Min.X+150, b.Min.Y+280, "down", 2); err != nil {
		t.Fatal(err)
	}
	work.wants("wheel -240")
	untouched("canvas")

	if err := d.Click(ctx, 5, 5, "left", 1); !errors.Is(err, ErrOutsideWindow) {
		t.Errorf("a click outside: %v", err)
	}

	// The person signs in by hand in the agent's window. The next step waits.
	activate(work.hwnd)
	raw := func(vk uint16) { // like a real key: Actilo does not know about it
		for _, up := range []uint32{0, keyEventKeyUp} {
			in := winKbdInput{Type: inputKeyboard, Ki: keybdInput{WVk: vk, DwFlags: up}}
			_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
			time.Sleep(60 * time.Millisecond)
		}
	}
	time.Sleep(400 * time.Millisecond)
	raw(0x10)
	pressed := time.Now()
	activate(user.hwnd)
	click("Gift")
	if waited := time.Since(pressed); waited < touchPause-300*time.Millisecond || waited > touchPause+4*time.Second {
		t.Errorf("the agent went on %s after the person's last key", waited)
	}
	work.wants("gift False")

	// Steps sent together take the focus once.
	untouched("before the batch")
	user.clear()
	d.Batch(func() {
		for _, keys := range []string{"tab", "tab", "tab"} {
			if err := d.PressKey(ctx, keys, 1); err != nil {
				t.Error(err)
			}
		}
	})
	time.Sleep(300 * time.Millisecond)
	if n := strings.Count(user.lines(), "deactivated"); n != 1 {
		t.Errorf("three steps took the focus %d times", n)
	}
	untouched("batch")

	// A window that always stays on top is never clicked by mistake.
	_, _, _ = procSetWindowPos.Call(user.hwnd, ^uintptr(0), 0, 0, 0, 0, noMove)
	user.clear()
	if err := d.Click(ctx, b.Min.X+150, b.Min.Y+280, "left", 1); !errors.Is(err, ErrCovered) {
		t.Errorf("a click under a window on top: %v", err)
	}
	if strings.Contains(user.lines(), "canvas") {
		t.Errorf("the click went to the person's window: %q", user.lines())
	}
	_, _, _ = procSetWindowPos.Call(user.hwnd, ^uintptr(1), 0, 0, 0, 0, noMove)
	activate(user.hwnd)

	// A window that comes to the front in the middle of a text gets none of it.
	click("Customer")
	for _, keys := range []string{"end", "shift+home"} {
		if err := d.PressKey(ctx, keys, 1); err != nil {
			t.Fatal(err)
		}
	}
	user.clear()
	const long = "The quick brown fox jumps over the lazy dog, twice."
	go func() {
		for range 200 {
			if strings.Contains(work.lines(), "text The quick") {
				activate(user.hwnd)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if err := d.TypeText(ctx, long); err != nil {
		t.Fatal(err)
	}
	work.wants("text " + long)
	if strings.Contains(user.lines(), "text") {
		t.Errorf("text went to the person's window: %q", user.lines())
	}

	// A frozen app does not freeze the agent.
	click("File")
	click("Freeze")
	work.wants("frozen")
	frozen := time.Now()
	if _, err := d.Capture(ctx); !errors.Is(err, ErrNotResponding) {
		t.Errorf("a picture of a frozen app: %v", err)
	}
	if err := d.PressKey(ctx, "tab", 1); !errors.Is(err, ErrNotResponding) {
		t.Errorf("a key for a frozen app: %v", err)
	}
	if took := time.Since(frozen); took > 7*time.Second {
		t.Errorf("it took %s to notice", took)
	}
	for range 120 {
		if strings.Contains(work.lines(), "back") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := d.Capture(ctx); err != nil {
		t.Errorf("after it came back: %v", err)
	}
	activate(user.hwnd)

	// The person puts the window away: it still works, and stays behind.
	_, _, _ = procShowWindowFocus.Call(work.hwnd, 6)
	time.Sleep(300 * time.Millisecond)
	activate(user.hwnd)
	if _, err := d.Capture(ctx); err != nil {
		t.Errorf("minimized: %v", err)
	}
	untouched("minimized")

	_ = work.cmd.Process.Kill()
	_ = work.cmd.Wait()
	time.Sleep(200 * time.Millisecond)
	if _, err := d.Capture(ctx); !errors.Is(err, ErrWindowGone) {
		t.Errorf("closed: %v", err)
	}
	if err := d.TypeText(ctx, "x"); !errors.Is(err, ErrWindowGone) {
		t.Errorf("typing after it was closed: %v", err)
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
