package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// recordingBrain replays turns and keeps what it was asked. A turn holding
// only "ERROR" fails like a model service that is down.
type recordingBrain struct {
	turns [][]string
	seen  []provider.TurnInput
	hook  func(turn int)
}

func (*recordingBrain) Name() string { return "recording" }
func (b *recordingBrain) StreamTurn(_ context.Context, in provider.TurnInput) (<-chan provider.StreamChunk, error) {
	i := len(b.seen)
	b.seen = append(b.seen, in)
	if b.hook != nil {
		b.hook(i)
	}
	if i >= len(b.turns) {
		return nil, errors.New("unexpected turn")
	}
	if b.turns[i][0] == "ERROR" {
		return nil, errors.New("service unavailable")
	}
	ch := make(chan provider.StreamChunk, len(b.turns[i])+1)
	for _, l := range b.turns[i] {
		ch <- provider.StreamChunk{Line: l}
	}
	ch <- provider.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func runDone(t *testing.T, mode string, edit func(*config.Config), turns ...[]string) (RunResult, *recordingBrain, *driver.MockDriver) {
	t.Helper()
	cfg := config.Default()
	cfg.SettleTimeout = 20 * time.Millisecond
	if mode != "" {
		cfg.Mode = mode
	}
	if edit != nil {
		edit(&cfg)
	}
	drv := driver.NewMockDriver()
	brain := &recordingBrain{turns: turns}
	res, err := NewEngine(cfg, drv, brain).Run(context.Background(), "make the chart a bar chart, with the legend below")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(brain.seen) != len(turns) {
		t.Fatalf("model called %d times, want %d", len(brain.seen), len(turns))
	}
	return res, brain, drv
}

func TestDoneIsCheckedOnANewScreenshot(t *testing.T) {
	res, brain, _ := runDone(t, "", nil,
		[]string{"click_element 1", "done Chart changed"},
		[]string{"done Bar chart is shown"},
	)
	if res.State != StateCompleted || res.Summary != "Bar chart is shown" || res.Turns != 2 {
		t.Fatalf("unexpected result %+v", res)
	}
	if brain.seen[0].DoneClaim != "" || brain.seen[1].DoneClaim != "Chart changed" {
		t.Fatalf("wrong claims: %q then %q", brain.seen[0].DoneClaim, brain.seen[1].DoneClaim)
	}
	if string(brain.seen[0].ScreenshotJPEG) == string(brain.seen[1].ScreenshotJPEG) {
		t.Fatal("the check used the screenshot from before the action")
	}
}

func TestDoneTooEarlyGoesOn(t *testing.T) {
	res, brain, drv := runDone(t, "", nil,
		[]string{"click_element 1", "done All set"},
		[]string{"click_element 3", "done All set"}, // the legend was missing
		[]string{"done Bar chart, legend below"},
	)
	if snap := drv.StateSnapshot(); snap["chart_type"] != "bar" || snap["legend_pos"] != "bottom" {
		t.Fatalf("the missing step did not run: %+v", snap)
	}
	if res.Summary != "Bar chart, legend below" || brain.seen[2].DoneClaim == "" {
		t.Fatalf("the repaired result was not checked again: %+v", res)
	}
}

func TestDoneCheckWaitsForASlowScreen(t *testing.T) {
	_, brain, _ := runDone(t, "", nil,
		[]string{"click_element 1", "done Opened"},
		[]string{"wait 10"},
		[]string{"done Opened"},
	)
	if brain.seen[2].DoneClaim != "Opened" {
		t.Fatal("waiting dropped the check")
	}
}

func TestDoneNotConfirmedIsSaid(t *testing.T) {
	again := []string{"click_element 1", "done Finished"}
	cases := map[string]struct {
		edit  func(*config.Config)
		turns [][]string
	}{
		"never settles":   {nil, [][]string{again, again, again, again}},
		"no step left":    {func(c *config.Config) { c.MaxSteps = 1 }, [][]string{again}},
		"model goes away": {nil, [][]string{again, {"ERROR"}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			res, _, _ := runDone(t, "", tc.edit, tc.turns...)
			if res.State != StateCompleted || res.Summary != "Not confirmed on the screen: Finished" {
				t.Fatalf("unexpected result %+v", res)
			}
		})
	}
}

func TestDoneNeedsNoCheck(t *testing.T) {
	cases := map[string]struct {
		mode string
		edit func(*config.Config)
		turn []string
	}{
		"nothing changed": {"", nil, []string{"say It is 5 pm", "done It is 5 pm"}},
		"dry run":         {"dry-run", nil, []string{"click_element 1", "done Changed"}},
		"guide":           {"guide", nil, []string{"point 125,812 : Here", "done Shown"}},
		"turned off":      {"", func(c *config.Config) { c.VerifyDone = false }, []string{"click_element 1", "done Changed"}},
		"closing Actilo":  {"", nil, []string{"click_element 1", "quit"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			res, _, _ := runDone(t, tc.mode, tc.edit, tc.turn)
			if res.State != StateCompleted || strings.Contains(res.Summary, "Not confirmed") {
				t.Fatalf("unexpected result %+v", res)
			}
		})
	}
}

func TestSteeringReplacesTheCheck(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 20 * time.Millisecond
	brain := &recordingBrain{turns: [][]string{
		{"click_element 1", "done Changed"},
		{"click_element 2", "done Legend on the right"},
		{"done Legend on the right"},
	}}
	eng := NewEngine(cfg, driver.NewMockDriver(), brain)
	brain.hook = func(turn int) {
		if turn == 0 {
			eng.steerCh <- "put the legend on the right"
		}
	}
	res, err := eng.Run(context.Background(), "make it a bar chart")
	if err != nil || res.Summary != "Legend on the right" {
		t.Fatalf("unexpected result %+v %v", res, err)
	}
	if in := brain.seen[1]; in.DoneClaim != "" || in.SteeringNote == "" {
		t.Fatalf("the old result was checked instead of the new request: %+v", in.DoneClaim)
	}
}

func TestRunOutOfStepsIsNotCompleted(t *testing.T) {
	cfg := config.Default()
	cfg.SettleTimeout = 20 * time.Millisecond
	cfg.MaxSteps = 2
	brain := &recordingBrain{turns: [][]string{{"click_element 1"}, {"click_element 2"}}}
	res, err := NewEngine(cfg, driver.NewMockDriver(), brain).Run(context.Background(), "a long task")
	if err != nil || res.State != StateStopped || !strings.Contains(res.Summary, "without finishing") {
		t.Fatalf("unexpected result %+v %v", res, err)
	}
}

// A model can send a sentence and a command without the line break between them.
func TestCommandGluedToASentenceRuns(t *testing.T) {
	_, _, drv := runDone(t, "", nil,
		[]string{"say I will change it.click_element 1", "done Chart changed"},
		[]string{"done Chart changed"},
	)
	if snap := drv.StateSnapshot(); snap["chart_type"] != "bar" {
		t.Fatalf("the command was lost: %+v", snap)
	}
}
