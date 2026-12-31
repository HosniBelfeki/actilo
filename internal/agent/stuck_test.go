package agent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// silentBrain opens a stream and never sends anything.
type silentBrain struct{}

func (silentBrain) Name() string { return "silent" }
func (silentBrain) StreamTurn(ctx context.Context, _ provider.TurnInput) (<-chan provider.StreamChunk, error) {
	ch := make(chan provider.StreamChunk)
	go func() { <-ctx.Done(); close(ch) }()
	return ch, nil
}

// loopBrain answers every turn with the same steps and never finishes.
type loopBrain struct{ turns atomic.Int32 }

func (*loopBrain) Name() string { return "loop" }
func (b *loopBrain) StreamTurn(_ context.Context, _ provider.TurnInput) (<-chan provider.StreamChunk, error) {
	b.turns.Add(1)
	ch := make(chan provider.StreamChunk, 3)
	ch <- provider.StreamChunk{Line: "press ctrl+l"}
	ch <- provider.StreamChunk{Line: "wait 10"}
	ch <- provider.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func TestSilentModelDoesNotHang(t *testing.T) {
	cfg := config.Default()
	cfg.StreamIdleTimeout = 150 * time.Millisecond
	eng := NewEngine(cfg, driver.NewMockDriver(), silentBrain{})
	start := time.Now()
	res, err := eng.Run(context.Background(), "do something complicated")
	if err == nil || res.State != StateError || !strings.Contains(res.Summary, "stopped answering") {
		t.Fatalf("expected a stopped-answering error, got %+v %v", res, err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("run took too long to give up")
	}
}

func TestRepeatedStepsStop(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 20 * time.Millisecond
	brain := &loopBrain{}
	eng := NewEngine(cfg, driver.NewMockDriver(), brain)
	res, err := eng.Run(context.Background(), "find the settings page")
	if err == nil || res.State != StateError || !strings.Contains(res.Summary, "repeated") {
		t.Fatalf("expected repeat detection, got %+v %v", res, err)
	}
	if n := brain.turns.Load(); n != giveUpAfter {
		t.Fatalf("expected %d turns before stopping, got %d", giveUpAfter, n)
	}
}

func TestRunTimeout(t *testing.T) {
	cfg := config.Default()
	cfg.RunTimeout = 120 * time.Millisecond
	cfg.StreamIdleTimeout = 10 * time.Second
	eng := NewEngine(cfg, driver.NewMockDriver(), silentBrain{})
	res, err := eng.Run(context.Background(), "a long task")
	if err == nil || !strings.Contains(res.Summary, "without finishing") {
		t.Fatalf("expected a run timeout, got %+v %v", res, err)
	}
}

func TestQuitCommandCallsHook(t *testing.T) {
	cfg := config.Default()
	eng := NewEngine(cfg, driver.NewMockDriver(), provider.NewScriptedMockBrain([][]string{{"quit"}}))
	quit := make(chan struct{}, 1)
	eng.SetQuitHook(func() { quit <- struct{}{} })
	res, err := eng.Run(context.Background(), "please close yourself")
	if err != nil || res.Summary != "Closing Actilo" {
		t.Fatalf("unexpected result %+v %v", res, err)
	}
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("quit hook was not called")
	}
	// The instant phrase works too, with no model call.
	eng2 := NewEngine(cfg, driver.NewMockDriver(), silentBrain{})
	eng2.SetQuitHook(func() { quit <- struct{}{} })
	if _, err := eng2.Run(context.Background(), "close Actilo"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("instant quit did not call the hook")
	}
}

func TestSetBrainSwitchesModel(t *testing.T) {
	eng := NewEngine(config.Default(), driver.NewMockDriver(), silentBrain{})
	eng.SetBrain(&loopBrain{})
	if eng.Brain().Name() != "loop" {
		t.Fatal("SetBrain did not switch the brain")
	}
}

func TestModelIsToldAboutABadReply(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 20 * time.Millisecond
	junk := []string{`<parameter name="x">162</parameter>`}
	brain := &recordingBrain{turns: [][]string{junk, {"done Nothing to do"}}}
	res, err := NewEngine(cfg, driver.NewMockDriver(), brain).Run(context.Background(), "look at the screen")
	if err != nil || res.State != StateCompleted {
		t.Fatalf("unexpected result %+v %v", res, err)
	}
	if brain.seen[0].BadReply || !brain.seen[1].BadReply {
		t.Fatal("the model was not told that its reply was not understood")
	}

	brain = &recordingBrain{turns: [][]string{junk, junk, junk}}
	res, err = NewEngine(cfg, driver.NewMockDriver(), brain).Run(context.Background(), "look at the screen")
	if err == nil || !strings.Contains(res.Summary, "did not answer with commands") {
		t.Fatalf("unexpected result %+v %v", res, err)
	}
}
