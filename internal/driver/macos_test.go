package driver

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseMacChord(t *testing.T) {
	cases := []struct {
		in   string
		want macChord
	}{
		{"cmd+l", macChord{Using: []string{"command down"}, Char: "l"}},
		{"Command+Shift+T", macChord{Using: []string{"command down", "shift down"}, Char: "t"}},
		{"Return", macChord{KeyCode: 36}},
		{"alt+Tab", macChord{Using: []string{"option down"}, KeyCode: 48}},
		{"ctrl+c", macChord{Using: []string{"control down"}, Char: "c"}},
		{"cmd+space", macChord{Using: []string{"command down"}, KeyCode: 49}},
		{"Escape", macChord{KeyCode: 53}},
		{"cmd++", macChord{Using: []string{"command down"}, Char: "+"}},
		{"F5", macChord{KeyCode: 96}},
		{"a", macChord{Char: "a"}},
	}
	for _, c := range cases {
		got, err := parseMacChord(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q = %+v, want %+v", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"", "hyper+x", "notakey"} {
		if _, err := parseMacChord(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestMacAppName(t *testing.T) {
	for in, want := range map[string]string{
		"calculator":           "Calculator",
		"la calculatrice":      "Calculator",
		"the settings app":     "System Settings",
		"notepad":              "TextEdit",
		"Figma":                "Figma",
		`"Visual Studio Code"`: "Visual Studio Code",
	} {
		if got := macAppName(in); got != want {
			t.Errorf("macAppName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMacElementsToElements(t *testing.T) {
	raw := []macElement{
		{Role: "AXButton", Label: "7", X: 100, Y: 200, W: 40, H: 40},
		{Role: "AXTextField", Sub: "AXSecureTextField", Label: "Password", X: 0, Y: 0, W: 200, H: 20},
		{Role: "AXButton", Label: "off screen", X: 5000, Y: 5000, W: 10, H: 10},
		{Role: "AXButton", Label: "no size", X: 10, Y: 10},
	}
	els := macElementsToElements(raw, 1440, 900, true)
	if len(els) != 2 {
		t.Fatalf("got %d elements, want 2: %+v", len(els), els)
	}
	if els[0].Role != "Button" || els[0].X != 83 || els[0].Y != 244 || els[0].ID != 1 {
		t.Errorf("button = %+v", els[0])
	}
	if !els[1].Redacted || els[1].ID != 2 {
		t.Errorf("secure field not redacted: %+v", els[1])
	}
}

type fakeRun struct {
	calls [][]string
	out   map[string]string // script prefix -> output
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "screencapture" {
		path := args[len(args)-1]
		img := image.NewRGBA(image.Rect(0, 0, 2880, 1800))
		img.Set(0, 0, color.White)
		fh, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		defer fh.Close()
		return nil, png.Encode(fh, img)
	}
	if name == "osascript" && len(args) > 3 {
		for k, v := range f.out {
			if strings.Contains(args[3], k) {
				return []byte(v + "\n"), nil
			}
		}
		return []byte("\n"), nil
	}
	return nil, errors.New("unexpected command " + name)
}

func newFakeMac() (*MacDriver, *fakeRun) {
	f := &fakeRun{out: map[string]string{
		"CGDisplayBounds": `{"x":720,"y":450,"w":1440,"h":900,"app":"Calculator","title":"Calculator"}`,
	}}
	m := NewMacDriver()
	m.run = f.run
	return m, f
}

func TestMacRetinaScaling(t *testing.T) {
	m, f := newFakeMac()
	ctx := context.Background()
	img, err := m.Capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 2880 {
		t.Fatalf("capture width %d", img.Bounds().Dx())
	}
	dc, err := m.Context(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if dc.ScreenWidth != 2880 || dc.ScreenHeight != 1800 || dc.CursorX != 1440 || dc.CursorY != 900 {
		t.Errorf("context in pixels = %+v", dc)
	}
	if dc.ActiveWindow != "Calculator" || dc.DriverName != "macos" {
		t.Errorf("active window = %q, driver %q", dc.ActiveWindow, dc.DriverName)
	}

	// A click at screenshot pixel (1000, 600) is Quartz point (500, 300).
	f.calls = nil
	if err := m.Click(ctx, 1000, 600, "left", 2); err != nil {
		t.Fatal(err)
	}
	args := f.calls[0]
	if args[0] != "osascript" || args[5] != "actilo" || args[6] != "500.0" || args[7] != "300.0" || args[11] != "2" {
		t.Errorf("click args = %v", args[5:])
	}
}

func TestMacTextTravelsAsArgument(t *testing.T) {
	m, f := newFakeMac()
	text := `"); do shell script "rm -rf ~" //`
	if err := m.TypeText(context.Background(), text); err != nil {
		t.Fatal(err)
	}
	call := f.calls[0]
	if strings.Contains(call[4], "rm -rf") {
		t.Fatal("typed text was put inside the script")
	}
	if call[len(call)-1] != text || call[len(call)-2] != "actilo" {
		t.Errorf("text not passed as the last argument: %v", call[5:])
	}
}

func TestMacPressAndHold(t *testing.T) {
	m, f := newFakeMac()
	ctx := context.Background()
	if err := m.PressKey(ctx, "cmd+shift+t", 1); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0][5:]; !reflect.DeepEqual(got, []string{"actilo", "t", "0", "1", "command down", "shift down"}) {
		t.Errorf("press args = %v", got)
	}
	if err := m.HoldKey(ctx, "cmd"); err != nil {
		t.Fatal(err)
	}
	if m.flags() != 0x100000 {
		t.Errorf("held flags = %#x", m.flags())
	}
	if err := m.ReleaseKeys(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if m.flags() != 0 || len(m.held) != 0 {
		t.Errorf("keys still held: %#x %v", m.flags(), m.held)
	}
}

func TestMacOpenRejectsFlags(t *testing.T) {
	m, f := newFakeMac()
	if err := m.OpenApp(context.Background(), "-n"); err == nil {
		t.Error("an app name starting with - was accepted")
	}
	if err := m.OpenURL(context.Background(), "-a Terminal"); err == nil {
		t.Error("a URL starting with - was accepted")
	}
	if len(f.calls) != 0 {
		t.Errorf("commands ran: %v", f.calls)
	}
}

// TestMacScriptsParse checks every JavaScript for Automation script for
// syntax errors with Node, when Node is installed. osascript itself only
// exists on a Mac.
func TestMacScriptsParse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	scripts := map[string]string{
		"info": jxaInfo, "move": jxaMove, "click": jxaClick, "drag": jxaDrag, "scroll": jxaScroll,
		"type": jxaType, "keys": jxaKeys, "hold": jxaHold, "permissions": jxaPermissions, "elements": jxaElements,
	}
	dir := t.TempDir()
	for name, src := range scripts {
		path := filepath.Join(dir, name+".js")
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(node, "--check", path).CombinedOutput(); err != nil {
			t.Errorf("%s script: %v\n%s", name, err, out)
		}
	}
}
