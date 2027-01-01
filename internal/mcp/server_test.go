package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

func TestMCPInitializeListAndTools(t *testing.T) {
	cfg := config.Default()
	drv := driver.NewMockDriver()
	brain := provider.NewMockBrain()
	eng := agent.NewEngine(cfg, drv, brain)
	srv := NewServer(cfg, drv, eng)
	srv.Version = "v9.8.7"

	requests := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"desktop_act","arguments":{"commands":"click_element 1"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"desktop_act","arguments":{"commands":"url file:///etc/passwd"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(requests), &out); err != nil {
		t.Fatalf("Serve() error = %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 responses, got %d: %s", len(lines), out.String())
	}

	if !strings.Contains(lines[0], `"version":"9.8.7"`) {
		t.Errorf("initialize does not give the version of Actilo: %s", lines[0])
	}
	if drv.StateSnapshot()["chart_type"] != "bar" {
		t.Fatalf("expected desktop_act to switch chart_type=bar")
	}

	var blockedResp rpcResponse
	if err := json.Unmarshal([]byte(lines[3]), &blockedResp); err != nil {
		t.Fatalf("unmarshal resp 4: %v", err)
	}
	resMap := blockedResp.Result.(map[string]any)
	if resMap["isError"] != true {
		t.Fatalf("expected safety block isError=true for file:// URL, got %+v", resMap)
	}
}

type labelledDriver struct {
	*driver.MockDriver
	label string
}

func (d labelledDriver) Elements(context.Context, bool) ([]driver.Element, error) {
	return []driver.Element{{ID: 1, Role: "Button", Label: d.label, X: 500, Y: 500, Width: 100, Height: 40}}, nil
}

func TestDesktopActUsesTheFullGate(t *testing.T) {
	for _, tc := range []struct {
		label, command string
		refused        bool
	}{
		{"Envoyer", "click_element 1", true},
		{"Payment - Pay now", "click_element 1", true},
		{"Send", "click 500,500", true},
		{"Bar chart", "click 500,500", false},
	} {
		cfg := config.Default()
		drv := labelledDriver{driver.NewMockDriver(), tc.label}
		srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
		_, err := srv.callTool(context.Background(), "desktop_act", map[string]any{"commands": tc.command})
		if refused := err != nil && strings.Contains(err.Error(), "safety gate"); refused != tc.refused {
			t.Errorf("%s on %q: refused = %v (err %v), want %v", tc.command, tc.label, refused, err, tc.refused)
		}
	}
}

func TestToolsAreDocumentedAndAnnotated(t *testing.T) {
	readOnly := map[string]bool{"desktop_snapshot": true, "desktop_elements": true, "desktop_windows": true}
	destructive := map[string]bool{"desktop_act": true, "desktop_task": true}
	for _, tool := range toolSchemas() {
		name := tool["name"].(string)
		if tool["title"] == "" || len(tool["description"].(string)) < 100 {
			t.Errorf("%s needs a title and a full description", name)
		}
		hints := tool["annotations"].(map[string]any)
		if hints["readOnlyHint"] != readOnly[name] || hints["destructiveHint"] != destructive[name] {
			t.Errorf("%s has the wrong hints: %v", name, hints)
		}
		for param, schema := range tool["inputSchema"].(map[string]any)["properties"].(map[string]any) {
			p := schema.(map[string]any)
			if p["description"] == "" {
				t.Errorf("%s: %s has no description", name, param)
			}
			// The examples are what a model copies, so they must parse.
			for _, ex := range p["examples"].([]string) {
				if name == "desktop_task" {
					continue
				}
				if param == "zoom" {
					ex = "zoom " + ex
				}
				if _, err := dsl.ParseBatch(ex); err != nil {
					t.Errorf("%s: example %q does not parse: %v", name, ex, err)
				}
			}
		}
	}
}

// Every command form named in the descriptions must be one the parser accepts.
func TestDescribedCommandsParse(t *testing.T) {
	for _, line := range []string{
		"click 1,2", "doubleclick 1,2", "rightclick 1,2", "click_element 3", "move 1,2", "drag 1,2 3,4",
		"scroll down", "scroll up 5 1,2", "type hello", "press ctrl+s", "press Tab 3", "open calculator",
		"url https://example.com", "wait 800",
		"point 1,2 #38bdf8 id a : Here", "rect 1,2 3,4 red id a : Here", "arrow 1,2 3,4 red id a : Here",
		"circle 1,2,30 red id a", "label 1,2 red : Here", "clear a", "clear",
	} {
		if _, err := dsl.ParseLine(line); err != nil {
			t.Errorf("%q: %v", line, err)
		}
	}
}

func TestDesktopActRefusesWhatItCannotRun(t *testing.T) {
	for _, bad := range []string{"hold shift", "release", "say hi", "done", "quit", "point 1,2", "wait 60001"} {
		drv := driver.NewMockDriver()
		cfg := config.Default()
		srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
		_, err := srv.callTool(context.Background(), "desktop_act", map[string]any{"commands": "click_element 1\n" + bad})
		if err == nil || !strings.Contains(err.Error(), "nothing was run") {
			t.Errorf("%q: got error %v, want a refusal", bad, err)
		}
		if drv.StateSnapshot()["chart_type"] == "bar" {
			t.Errorf("%q: the click before it ran", bad)
		}
	}
}

func TestDesktopActMovesRelativelyAndWaits(t *testing.T) {
	ctx := context.Background()
	drv := driver.NewMockDriver()
	cfg := config.Default()
	srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
	if err := drv.MoveMouse(ctx, 100, 100, "fast"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := srv.callTool(ctx, "desktop_act", map[string]any{"commands": "move +10,-20\nwait 60"}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 60*time.Millisecond {
		t.Errorf("wait 60 returned after %v", d)
	}
	if p, _ := drv.CursorPosition(ctx); p.X != 110 || p.Y != 80 {
		t.Errorf("cursor at %+v, want 110,80", p)
	}
}

type noOverlayDriver struct{ *driver.MockDriver }

func (noOverlayDriver) Capabilities() driver.Capabilities { return driver.Capabilities{Name: "test"} }

func TestDesktopAnnotateSaysWhenItCannotDraw(t *testing.T) {
	cfg := config.Default()
	drv := noOverlayDriver{driver.NewMockDriver()}
	srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
	if _, err := srv.callTool(context.Background(), "desktop_annotate", map[string]any{"command": "point 1,2 : Here"}); err == nil {
		t.Error("drawing reported success on a desktop that cannot show it")
	}
	if _, err := srv.callTool(context.Background(), "desktop_annotate", map[string]any{"command": "clear"}); err != nil {
		t.Errorf("clear failed: %v", err)
	}
}

type unreadDriver struct{ *driver.MockDriver }

func (unreadDriver) Elements(context.Context, bool) ([]driver.Element, error) {
	return nil, driver.ErrControlsUnread
}

func TestUnreadControlsStopClicksByPosition(t *testing.T) {
	cfg := config.Default()
	drv := unreadDriver{driver.NewMockDriver()}
	srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
	act := func(line string) error {
		_, err := srv.callTool(context.Background(), "desktop_act", map[string]any{"commands": line})
		return err
	}
	for _, line := range []string{"click 500,500", "doubleclick 500,500", "rightclick 500,500"} {
		if err := act(line); err == nil || !strings.Contains(err.Error(), "controls_unread") {
			t.Errorf("%s: error = %v, want a refusal", line, err)
		}
	}
	if err := act("press Tab"); err != nil {
		t.Errorf("the keyboard is refused too: %v", err)
	}
	res, err := srv.callTool(context.Background(), "desktop_snapshot", nil)
	if err != nil || !strings.Contains(res["content"].([]map[string]any)[0]["text"].(string), "elements_error") {
		t.Errorf("the snapshot does not say that the controls are missing: %v", err)
	}
}

func TestSnapshotWithZoom(t *testing.T) {
	cfg := config.Default()
	drv := driver.NewMockDriver()
	srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
	parts := func(args map[string]any) ([]map[string]any, error) {
		res, err := srv.callTool(context.Background(), "desktop_snapshot", args)
		if err != nil {
			return nil, err
		}
		return res["content"].([]map[string]any), nil
	}
	if c, err := parts(nil); err != nil || len(c) != 2 {
		t.Fatalf("%d parts, %v", len(c), err)
	}
	if c, err := parts(map[string]any{"zoom": "0,0 300,200"}); err != nil || len(c) != 3 || c[2]["mimeType"] != "image/png" {
		t.Fatalf("%d parts, %v", len(c), err)
	}
	clean, _ := parts(nil)
	lined, err := parts(map[string]any{"grid": true})
	if err != nil || clean[1]["data"] == lined[1]["data"] {
		t.Fatalf("the grid is the same with and without: %v", err)
	}
	again, _ := parts(nil)
	if again[1]["data"] != clean[1]["data"] {
		t.Fatal("the grid stays on")
	}
	if _, err := parts(map[string]any{"zoom": "the top left"}); err == nil {
		t.Fatal("a zoom that makes no sense was accepted")
	}
}

// sharedDriver is a desktop where the agent has a window of its own.
type sharedDriver struct {
	*driver.MockDriver
	shared bool
	own    int64
	fail   error

	batches int
}

func (d *sharedDriver) ShareDesktop(string) { d.shared = true }
func (d *sharedDriver) Batch(fn func())     { d.batches++; fn() }
func (d *sharedDriver) Windows(context.Context) ([]driver.Window, error) {
	return []driver.Window{{ID: 1, Title: "Mail", Front: true}, {ID: 2, Title: "Shop", Own: d.own == 2}}, nil
}
func (d *sharedDriver) UseWindow(_ context.Context, id int64) error { d.own = id; return nil }
func (d *sharedDriver) OwnWindow(context.Context) (driver.Window, bool) {
	return driver.Window{ID: d.own, Title: "Shop", Own: true}, d.own != 0
}
func (d *sharedDriver) TypeText(ctx context.Context, text string) error {
	if d.fail != nil {
		return d.fail
	}
	return d.MockDriver.TypeText(ctx, text)
}

func TestAgentPicksAWindowAndIsToldWhereTheUserIs(t *testing.T) {
	cfg := config.Default()
	drv := &sharedDriver{MockDriver: driver.NewMockDriver()}
	srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
	if !drv.shared {
		t.Fatal("the desktop is not shared")
	}
	text := func(tool string, args map[string]any) string {
		t.Helper()
		res, err := srv.callTool(context.Background(), tool, args)
		if err != nil {
			t.Fatal(err)
		}
		return res["content"].([]map[string]any)[0]["text"].(string)
	}
	if got := text("desktop_snapshot", nil); strings.Contains(got, "another window") {
		t.Fatalf("a note without a window: %s", got)
	}
	if got := text("desktop_windows", map[string]any{"use": float64(2)}); drv.own != 2 || !strings.Contains(got, `"yours":true`) {
		t.Fatalf("window %d, %s", drv.own, got)
	}
	if got := text("desktop_snapshot", nil); !strings.Contains(got, "The user is working in another window") || !strings.Contains(got, `"title":"Shop"`) {
		t.Fatalf("snapshot: %s", got)
	}

	// The agent must know what already ran, or it would do it twice.
	drv.fail = driver.ErrUserBusy
	_, err := srv.callTool(context.Background(), "desktop_act", map[string]any{"commands": "press Tab\ntype hello"})
	if err == nil || !strings.Contains(err.Error(), "press Tab") || !strings.Contains(err.Error(), "do not repeat") {
		t.Fatalf("err = %v", err)
	}

	if drv.batches != 1 {
		t.Fatalf("one call made %d batches", drv.batches)
	}

	cfg.ShareDesktop = false
	plain := &sharedDriver{MockDriver: driver.NewMockDriver()}
	srv = NewServer(cfg, plain, nil)
	if _, err := srv.callTool(context.Background(), "desktop_windows", nil); err == nil || plain.shared {
		t.Fatal("shared although it is turned off")
	}
}
