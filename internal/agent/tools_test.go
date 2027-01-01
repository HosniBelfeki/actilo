package agent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

func quick() config.Config {
	cfg := config.Default()
	cfg.SettleTimeout = 20 * time.Millisecond
	cfg.VerifyDone = false
	return cfg
}

// onEvent calls do for every event of the kind, while the run goes on.
func onEvent(t *testing.T, e *Engine, kind string, do func(Event)) {
	t.Helper()
	events, stop := e.Subscribe()
	t.Cleanup(stop)
	go func() {
		for ev := range events {
			if ev.Type == kind {
				do(ev)
			}
		}
	}()
}

func TestZoomComesWithTheNextTurn(t *testing.T) {
	brain := &recordingBrain{turns: [][]string{{"zoom 100,100 300,200", "click 1,1"}, {"done Read it"}}}
	res, err := NewEngine(quick(), driver.NewMockDriver(), brain).Run(context.Background(), "read the small print")
	if err != nil || res.State != StateCompleted {
		t.Fatalf("%+v %v", res, err)
	}
	if res.ActionsRun != 0 {
		t.Fatal("a step after the zoom ran before the model could look")
	}
	if len(brain.seen[0].ZoomJPEG) != 0 || len(brain.seen[1].ZoomJPEG) == 0 || brain.seen[1].ZoomArea != "100,100 300,200" {
		t.Fatalf("zoom = %d bytes, area %q", len(brain.seen[1].ZoomJPEG), brain.seen[1].ZoomArea)
	}
}

func TestQuestionGoesToTheUserAndBack(t *testing.T) {
	brain := &recordingBrain{turns: [][]string{{"ask Which account? | Work | Home", "click 1,1"}, {"done Used it"}}}
	eng := NewEngine(quick(), driver.NewMockDriver(), brain)
	onEvent(t, eng, "question", func(ev Event) {
		if o, _ := ev.Meta["options"].([]string); len(o) != 2 || ev.Message != "Which account?" || eng.Question() == "" {
			t.Errorf("event = %+v", ev)
		}
		eng.Steer("ok") // a filler word while working, but an answer now
	})
	res, err := eng.Run(context.Background(), "sign in")
	if err != nil || res.State != StateCompleted || res.ActionsRun != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if a := brain.seen[1].Answer; !strings.Contains(a, "Which account?") || !strings.Contains(a, `USER_ANSWER: "ok"`) {
		t.Fatalf("answer = %q", a)
	}
	if brain.seen[1].SteeringNote != "" || eng.Question() != "" {
		t.Fatal("the answer was also taken as a correction")
	}
}

func TestStopWhileAsking(t *testing.T) {
	eng := NewEngine(quick(), driver.NewMockDriver(), &recordingBrain{turns: [][]string{{"ask Go on?"}}})
	onEvent(t, eng, "question", func(Event) { eng.Stop("enough") })
	res, _ := eng.Run(context.Background(), "do it")
	if res.State != StateStopped || eng.Question() != "" {
		t.Fatalf("%+v, question %q", res, eng.Question())
	}
}

func TestStuckModelIsToldToFindAnotherWay(t *testing.T) {
	same := []string{"click 500,500"}
	brain := &recordingBrain{turns: [][]string{same, same, {"press ctrl+l"}, {"done Found another way"}}}
	res, err := NewEngine(quick(), driver.NewMockDriver(), brain).Run(context.Background(), "find the third entry of the menu")
	if err != nil || res.State != StateCompleted {
		t.Fatalf("%+v %v", res, err)
	}
	var hints []int
	for _, in := range brain.seen {
		hints = append(hints, in.Stuck)
	}
	if hints[0] != 0 || hints[1] != 0 || hints[2] != 1 || hints[3] != 0 {
		t.Fatalf("hints = %v", hints)
	}
	if note := provider.FormatObservation(brain.seen[2]); !strings.Contains(note, "STUCK: you have now chosen these same steps 2 times") {
		t.Fatal(note)
	}
}

func TestGoingBackAndForthIsNoticed(t *testing.T) {
	a, b := []string{"press alt+left"}, []string{"press alt+right"}
	brain := &recordingBrain{turns: [][]string{a, b, a, b, a, b, a, b, a, b, a, b}}
	res, err := NewEngine(quick(), driver.NewMockDriver(), brain).Run(context.Background(), "compare the two pages")
	if err == nil || !strings.Contains(res.Summary, "without progress") {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestCommandRunsOnlyAfterApproval(t *testing.T) {
	file := filepath.Join(t.TempDir(), "made.txt")
	write := "write " + file + " | hello"
	for _, allow := range []bool{true, false} {
		_ = os.Remove(file)
		brain := &recordingBrain{turns: [][]string{{write}, {"done Finished"}}}
		eng := NewEngine(quick(), driver.NewMockDriver(), brain)
		onEvent(t, eng, "confirm_request", func(ev Event) {
			if ev.Command != write || !strings.Contains(ev.Message, file) || ev.Meta["seconds"].(float64) < 60 {
				t.Errorf("event = %+v", ev)
			}
			if _, err := os.Stat(file); err == nil {
				t.Error("the file was written before the approval")
			}
			eng.ResolveConfirm(ev.ConfirmID, allow)
		})
		if res, err := eng.Run(context.Background(), "save a note"); err != nil {
			t.Fatalf("%+v %v", res, err)
		}
		if _, err := os.Stat(file); (err == nil) != allow {
			t.Fatalf("allowed %v, but the file is there: %v", allow, err == nil)
		}
		if got := brain.seen[1].Output; strings.Contains(got, "saved") != allow {
			t.Fatalf("allowed %v, the model saw %q", allow, got)
		}
	}
}

func TestOutputReachesTheModelMarkedAsUntrusted(t *testing.T) {
	brain := &recordingBrain{turns: [][]string{{"run echo hello-from-shell", "click 1,1"}, {"done Finished"}}}
	eng := NewEngine(quick(), driver.NewMockDriver(), brain)
	onEvent(t, eng, "confirm_request", func(ev Event) { eng.ResolveConfirm(ev.ConfirmID, true) })
	res, err := eng.Run(context.Background(), "say hello")
	if err != nil || res.ActionsRun != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	note := provider.FormatObservation(brain.seen[1])
	if !strings.Contains(note, "[[UNTRUSTED_SCREEN_DATA source=\"command\"]]\nhello-from-shell") {
		t.Fatal(note)
	}
}

func TestDryRunGuideAndSwitchedOffRunNothing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "made.txt")
	for name, change := range map[string]func(*config.Config){
		"dry-run": func(c *config.Config) { c.Mode = "dry-run" },
		"guide":   func(c *config.Config) { c.Mode = "guide" },
		"off":     func(c *config.Config) { c.Commands = false },
	} {
		cfg := quick()
		change(&cfg)
		brain := &recordingBrain{turns: [][]string{{"write " + file + " | x"}, {"done Finished"}}}
		eng := NewEngine(cfg, driver.NewMockDriver(), brain)
		onEvent(t, eng, "confirm_request", func(ev Event) {
			t.Errorf("%s asked for an approval", name)
			eng.ResolveConfirm(ev.ConfirmID, true)
		})
		_, _ = eng.Run(context.Background(), "save a note")
		if _, err := os.Stat(file); err == nil {
			t.Fatalf("%s wrote a file", name)
		}
	}
}

func TestNobodyThereRefusesAtOnce(t *testing.T) {
	brain := &recordingBrain{turns: [][]string{{"run echo hi"}, {"ask Which one?"}, {"done Could not"}}}
	eng := NewEngine(quick(), driver.NewMockDriver(), brain)
	eng.SetUnattended(true)
	start := time.Now()
	if res, err := eng.Run(context.Background(), "try it"); err != nil {
		t.Fatalf("%+v %v", res, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("it waited for a person who is not there")
	}
	if brain.seen[1].Output != "" || !strings.Contains(brain.seen[2].Answer, "nobody can answer") {
		t.Fatalf("output %q, answer %q", brain.seen[1].Output, brain.seen[2].Answer)
	}
}

func TestWaitingForTheUserDoesNotUseUpTheTime(t *testing.T) {
	cfg := quick()
	cfg.RunTimeout = 1500 * time.Millisecond
	brain := &recordingBrain{turns: [][]string{{"ask Ready?"}, {"done Yes"}}}
	eng := NewEngine(cfg, driver.NewMockDriver(), brain)
	onEvent(t, eng, "question", func(Event) {
		time.Sleep(2 * time.Second)
		eng.Steer("yes")
	})
	if res, err := eng.Run(context.Background(), "wait for me"); err != nil || res.State != StateCompleted {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestOldTurnsLoseTheirControls(t *testing.T) {
	in := provider.TurnInput{Goal: "g", Elements: []driver.Element{{ID: 7, Role: "button", Label: "Save"}}, Answer: "USER_ANSWER: x", Output: strings.Repeat("o", 5000)}
	turn := provider.HistoryTurn{Role: "user", Text: provider.FormatObservation(in), Brief: provider.FormatBrief(in), ScreenshotJPEG: []byte{1}}
	got := trimHistoryScreenshots([]provider.HistoryTurn{turn, turn, turn}, 2)
	if strings.Contains(got[0].Text, "Save") || !strings.Contains(got[0].Text, "USER_ANSWER: x") || len(got[0].Text) > 1600 {
		t.Fatalf("oldest turn: %d characters", len(got[0].Text))
	}
	if !strings.Contains(got[1].Text, "Save") || !strings.Contains(turn.Text, "Save") {
		t.Fatal("a recent turn lost its controls")
	}
}

// cutBrain loses the connection in the turns that lost says.
type cutBrain struct {
	recordingBrain
	lost map[int]bool
	n    int
}

func (b *cutBrain) StreamTurn(ctx context.Context, in provider.TurnInput) (<-chan provider.StreamChunk, error) {
	b.n++
	src, err := b.recordingBrain.StreamTurn(ctx, in)
	if err != nil || !b.lost[b.n] {
		return src, err
	}
	out := make(chan provider.StreamChunk, 8)
	for c := range src {
		if !c.Done {
			out <- c
		}
	}
	out <- provider.StreamChunk{Err: provider.Unreachable{Service: "X", Cause: io.ErrUnexpectedEOF}}
	close(out)
	return out, nil
}

func TestRunGoesOnAfterALostConnection(t *testing.T) {
	brain := &cutBrain{lost: map[int]bool{2: true, 3: true}, recordingBrain: recordingBrain{turns: [][]string{
		{"ask Which one? | A | B"}, {""}, {"press Tab"}, {"done Finished"},
	}}}
	eng := NewEngine(quick(), driver.NewMockDriver(), brain)
	onEvent(t, eng, "question", func(Event) { eng.Steer("B") })
	res, err := eng.Run(context.Background(), "fill the form")
	if err != nil || res.State != StateCompleted || res.ActionsRun != 1 || res.Turns != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	// The answer of the user was in the turn that got lost, and comes again.
	if !strings.Contains(brain.seen[2].Answer, `"B"`) || brain.seen[3].Answer != "" {
		t.Fatalf("answers: %q, %q", brain.seen[2].Answer, brain.seen[3].Answer)
	}
	// The step before the second loss ran once, and the model knows about it.
	h := brain.seen[3].History
	if h[len(h)-1].Text != "press Tab" {
		t.Fatalf("history ends with %q", h[len(h)-1].Text)
	}

	brain = &cutBrain{lost: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}, recordingBrain: recordingBrain{turns: [][]string{{""}, {""}, {""}, {""}, {""}}}}
	res, err = NewEngine(quick(), driver.NewMockDriver(), brain).Run(context.Background(), "fill the form")
	if err == nil || res.State != StateError || brain.n != maxDropped+1 || !strings.Contains(res.Summary, "internet connection") {
		t.Fatalf("%d turns, %+v %v", brain.n, res, err)
	}
}
