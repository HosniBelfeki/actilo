package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/modes"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// watchedDriver records what the user would see.
type watchedDriver struct {
	*driver.MockDriver
	mu       sync.Mutex
	views    []driver.PresenceView
	glides   int
	clickErr error
}

func (d *watchedDriver) StartPresence(context.Context, int) {}

func (d *watchedDriver) SetPresence(v driver.PresenceView) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.views = append(d.views, v)
}

func (d *watchedDriver) GlideTo(context.Context, int, int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.glides++
	return nil
}

func (d *watchedDriver) Click(ctx context.Context, px, py int, button string, count int) error {
	if d.clickErr != nil {
		return d.clickErr
	}
	return d.MockDriver.Click(ctx, px, py, button, count)
}

func (d *watchedDriver) seen() []driver.PresenceView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]driver.PresenceView(nil), d.views...)
}

func (d *watchedDriver) last() driver.PresenceView {
	v := d.seen()
	if len(v) == 0 {
		return driver.PresenceView{}
	}
	return v[len(v)-1]
}

func newWatched(t *testing.T, mode modes.Mode) (*Server, *watchedDriver) {
	t.Helper()
	cfg := config.Default()
	cfg.Mode = string(mode)
	drv := &watchedDriver{MockDriver: driver.NewMockDriver()}
	srv := NewServer(cfg, drv, agent.NewEngine(cfg, drv, provider.NewMockBrain()))
	params, _ := json.Marshal(map[string]any{"clientInfo": map[string]any{"name": "claude-code"}})
	srv.handle(context.Background(), rpcRequest{Method: "initialize", Params: params})
	return srv, drv
}

func act(srv *Server, commands string) error {
	_, err := srv.runTool(context.Background(), "desktop_act", map[string]any{"commands": commands})
	return err
}

func TestUserSeesWhoActsAndWhatHappens(t *testing.T) {
	srv, drv := newWatched(t, modes.Drive)
	if err := act(srv, "click_element 1\ntype my secret note"); err != nil {
		t.Fatal(err)
	}
	outlined := false
	for _, v := range drv.seen() {
		if v.Agent != "Claude Code" {
			t.Errorf("agent = %q", v.Agent)
		}
		if strings.Contains(v.Caption, "secret") {
			t.Errorf("the badge shows typed text: %q", v.Caption)
		}
		outlined = outlined || !v.Target.Empty()
	}
	if !outlined {
		t.Error("the clicked control was never outlined")
	}
	if drv.last().Active {
		t.Error("the layer stays active after the call, so it would never hide")
	}
}

func TestDryRunShowsTheTargetWithoutClicking(t *testing.T) {
	srv, drv := newWatched(t, modes.DryRun)
	if err := act(srv, "click_element 1"); err != nil {
		t.Fatal(err)
	}
	if drv.glides != 1 || drv.last().State != driver.PresenceDryRun {
		t.Errorf("glides = %d, state = %q", drv.glides, drv.last().State)
	}
	if drv.StateSnapshot()["chart_type"] == "bar" {
		t.Error("a dry run clicked")
	}
}

func TestBlockedStepIsShown(t *testing.T) {
	srv, drv := newWatched(t, modes.Drive)
	if err := act(srv, "url file:///etc/passwd"); err == nil {
		t.Fatal("want a refusal")
	}
	if v := drv.last(); v.State != driver.PresenceBlocked || v.Caption == "" {
		t.Errorf("last view = %+v", v)
	}
}

// waitActive returns once a call is running.
func waitActive(t *testing.T, drv *watchedDriver) {
	t.Helper()
	for range 200 {
		if drv.last().Active {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the call never started")
}

func TestUserCanStopARunningCall(t *testing.T) {
	for name, stop := range map[string]func(*Server, *watchedDriver){
		"Esc twice": func(s *Server, _ *watchedDriver) { s.StopByUser() },
		"mouse":     func(_ *Server, d *watchedDriver) { _ = d.MoveMouse(context.Background(), 5, 5, "fast") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv, drv := newWatched(t, modes.Drive)
			done := make(chan error, 1)
			start := time.Now()
			go func() { done <- act(srv, "wait 20000\nclick_element 1") }()
			waitActive(t, drv)
			time.Sleep(50 * time.Millisecond)
			stop(srv, drv)
			err := <-done
			if err == nil || !strings.Contains(err.Error(), "ask before using the computer again") {
				t.Fatalf("error = %v", err)
			}
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("stopping took %v", d)
			}
			if drv.StateSnapshot()["chart_type"] == "bar" {
				t.Error("the step after the stop still ran")
			}
			if drv.last().State != driver.PresenceStopped {
				t.Errorf("last view = %+v", drv.last())
			}
			if err := act(srv, "click_element 1"); err == nil {
				t.Error("the agent could act again at once")
			}
			if _, err := srv.runTool(context.Background(), "desktop_elements", nil); err != nil {
				t.Errorf("reading the screen is refused too: %v", err)
			}
			srv.sess.mu.Lock()
			srv.sess.pausedUntil = time.Now()
			srv.sess.mu.Unlock()
			if err := act(srv, "click_element 1"); err != nil {
				t.Errorf("still refused after the pause: %v", err)
			}
		})
	}
}

func TestTakeoverDuringAGlideStopsTheBatch(t *testing.T) {
	srv, drv := newWatched(t, modes.Drive)
	drv.clickErr = driver.ErrUserTookOver
	err := act(srv, "press Tab\nclick_element 1\ntype hello")
	if err == nil || !strings.Contains(err.Error(), "press Tab") || strings.Contains(err.Error(), "hello") {
		t.Fatalf("error = %v, want only the finished step in it", err)
	}
	if srv.paused(time.Now()) == nil {
		t.Error("the agent may act again at once")
	}
}

func TestEscDoesNothingWhenNoAgentWorks(t *testing.T) {
	srv, drv := newWatched(t, modes.Drive)
	srv.StopByUser()
	if len(drv.seen()) != 0 || srv.paused(time.Now()) != nil {
		t.Error("Esc twice in normal work paused the agent")
	}
}

func TestDisplayName(t *testing.T) {
	for in, want := range map[string]string{
		"claude-code":                          "Claude Code",
		"claude-ai":                            "Claude",
		"codex-mcp-client":                     "Codex",
		"cursor-vscode":                        "Cursor",
		"cursory":                              "cursory",
		"My\nAgent\x07 \u202e":                 "My Agent",
		"":                                     "",
		"A name that is much too long to show": "A name that is much too lon…",
	} {
		if got := displayName(in); got != want {
			t.Errorf("displayName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMovingTheMouseBetweenCallsStopsTheAgent(t *testing.T) {
	srv, drv := newWatched(t, modes.Drive)
	if err := act(srv, "click_element 1"); err != nil {
		t.Fatal(err)
	}
	// Reading the screen in between does not end the watch.
	if _, err := srv.runTool(context.Background(), "desktop_elements", nil); err != nil {
		t.Fatal(err)
	}
	_ = drv.MoveMouse(context.Background(), 5, 5, "fast")
	for range 100 {
		if srv.paused(time.Now()) != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := act(srv, "click_element 1"); err == nil || !strings.Contains(err.Error(), "moved the mouse") {
		t.Fatalf("error = %v, want the stop", err)
	}
	if drv.last().State != driver.PresenceStopped {
		t.Errorf("last view = %+v", drv.last())
	}
}

func TestTheAgentsOwnMovesAreNotATakeover(t *testing.T) {
	srv, _ := newWatched(t, modes.Drive)
	for i := range 6 {
		if err := act(srv, []string{"move 100,100", "move 900,900"}[i%2]); err != nil {
			t.Fatalf("move %d: %v", i, err)
		}
		time.Sleep(120 * time.Millisecond)
	}
}
