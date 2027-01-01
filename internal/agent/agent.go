// Package agent orchestrates the real-time multimodal see -> think -> act
// loop, streaming DSL execution, mid-flight intent redirection, safety confirm
// gates, mouse-takeover protection, and perceptual screen-settle capture.
package agent

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/HosniBelfeki/actilo/internal/companion"
	"github.com/HosniBelfeki/actilo/internal/decide"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/gate"
	"github.com/HosniBelfeki/actilo/internal/instant"
	"github.com/HosniBelfeki/actilo/internal/modes"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/internal/safety"
	"github.com/HosniBelfeki/actilo/internal/screen"
	"github.com/HosniBelfeki/actilo/internal/trace"
	"github.com/HosniBelfeki/actilo/internal/workspace"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// RunState describes the agent's current lifecycle phase.
type RunState string

const (
	StateIdle           RunState = "idle"
	StateRunning        RunState = "running"
	StateAwaitingReview RunState = "awaiting_review"
	StatePaused         RunState = "paused"
	StateCompleted      RunState = "completed"
	StateStopped        RunState = "stopped"
	StateError          RunState = "error"
)

// Event is pushed to subscribers (CLI, WebSocket dashboard, MCP progress).
type Event struct {
	Timestamp time.Time      `json:"ts"`
	Type      string         `json:"type"` // state, caption, action, confirm_request, safety_blocked, frame, error, done
	State     RunState       `json:"state,omitempty"`
	Turn      int            `json:"turn,omitempty"`
	Message   string         `json:"message,omitempty"`
	Command   string         `json:"command,omitempty"`
	ConfirmID string         `json:"confirm_id,omitempty"`
	X         int            `json:"x,omitempty"`
	Y         int            `json:"y,omitempty"`
	LatencyMs int64          `json:"latency_ms,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// RunResult summarizes a finished agent task.
type RunResult struct {
	RunID      string        `json:"run_id"`
	State      RunState      `json:"state"`
	Summary    string        `json:"summary"`
	Turns      int           `json:"turns"`
	ActionsRun int           `json:"actions_run"`
	Duration   time.Duration `json:"duration"`
	Events     []trace.Event `json:"events,omitempty"`
}

type confirmPending struct {
	ch chan bool
}

// Engine executes computer-use runs on top of a DesktopDriver and Brain.
type Engine struct {
	cfg       config.Config
	driver    driver.DesktopDriver
	brain     provider.Brain
	policy    safety.Policy
	processor screen.Processor

	mu             sync.Mutex
	state          RunState
	mode           modes.Mode
	decider        decide.Decider
	speed          string // "fast", "balanced", "deliberate"
	sessionHistory []provider.HistoryTurn
	runCancel      context.CancelFunc
	turnCancel     context.CancelFunc
	steerCh        chan string
	steerAudioCh   chan []byte
	pauseCh        chan bool
	confirmMap     map[string]*confirmPending
	subscribers    map[chan Event]struct{}
	agentMoving    bool
	lastAgentPos   driver.Point
	hasAgentPos    bool
	latestFrame    screen.Frame
	output         string // what the last run, read or write gave back
	latestElems    []driver.Element
	elemsErr       error // of the last read of the controls
	latestContext  driver.DesktopContext
	quitHook       func()
	question       *question
	unattended     bool
	clock          *runClock
	latestRaw      image.Image
	lensState      companion.State
	lensCaption    string
	lensGen        int
}

// NewEngine constructs an agent Engine ready to run tasks.
func NewEngine(cfg config.Config, drv driver.DesktopDriver, brain provider.Brain) *Engine {
	policy := safety.DefaultPolicy(cfg.ConfirmAllActions)
	policy.NoCommands = !cfg.Commands
	return &Engine{
		cfg:          cfg,
		driver:       drv,
		brain:        brain,
		policy:       policy,
		processor:    screen.NewProcessor(cfg.CaptureMaxWidth, cfg.JPEGQuality, cfg.GridOverlay),
		state:        StateIdle,
		mode:         modes.MustParse(cfg.Mode),
		decider:      decide.New(cfg),
		speed:        "balanced",
		steerCh:      make(chan string, 4),
		steerAudioCh: make(chan []byte, 2),
		pauseCh:      make(chan bool, 4),
		confirmMap:   make(map[string]*confirmPending),
		subscribers:  make(map[chan Event]struct{}),
	}
}

// Subscribe registers a listener channel for real-time HUD/CLI events.
func (e *Engine) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	e.mu.Lock()
	e.subscribers[ch] = struct{}{}
	e.mu.Unlock()
	return ch, func() {
		e.mu.Lock()
		delete(e.subscribers, ch)
		close(ch)
		e.mu.Unlock()
	}
}

// State returns the current RunState.
func (e *Engine) State() RunState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

// SetPreferences sets the interaction mode (drive | background | guide |
// dry-run; "act" is accepted for drive) and cursor speed (fast | balanced |
// deliberate). Unknown values are ignored.
func (e *Engine) SetPreferences(mode, speed string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m, ok := modes.Parse(mode); ok {
		e.mode = m
	}
	if speed == "fast" || speed == "balanced" || speed == "deliberate" {
		e.speed = speed
	}
}

// Preferences returns current (mode, speed).
func (e *Engine) Preferences() (string, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return string(e.mode), e.speed
}

// Brain returns the model provider in use.
func (e *Engine) Brain() provider.Brain {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.brain
}

// SetBrain switches the model provider. The next run uses it; a run in
// progress keeps the brain it started with.
func (e *Engine) SetBrain(b provider.Brain) {
	if b == nil {
		return
	}
	e.mu.Lock()
	e.brain = b
	e.mu.Unlock()
}

// SetQuitHook sets what the quit command does (actilo pilot closes Actilo).
func (e *Engine) SetQuitHook(fn func()) {
	e.mu.Lock()
	e.quitHook = fn
	e.mu.Unlock()
}

// requestQuit runs the quit hook shortly after, so the final events reach
// the UI first.
func (e *Engine) requestQuit() {
	e.mu.Lock()
	fn := e.quitHook
	e.mu.Unlock()
	if fn != nil {
		time.AfterFunc(700*time.Millisecond, fn)
	}
}

// Mode returns the current interaction mode.
func (e *Engine) Mode() modes.Mode {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mode
}

// SetDecider replaces the decision lane (used by tests and embedders).
func (e *Engine) SetDecider(d decide.Decider) {
	if d == nil {
		d = decide.NewLocal()
	}
	e.mu.Lock()
	e.decider = d
	e.mu.Unlock()
}

// Decider returns the decision lane in use, so other entry points (MCP) apply
// the same checks as the agent.
func (e *Engine) Decider() decide.Decider { return e.currentDecider() }

func (e *Engine) currentDecider() decide.Decider {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.decider
}

// ResetSession clears multi-turn conversation memory and screen overlays.
func (e *Engine) ResetSession() {
	e.mu.Lock()
	e.sessionHistory = nil
	e.mu.Unlock()
	_ = e.driver.ClearOverlays(context.Background(), "")
	e.emit(Event{Type: "caption", Message: "Session memory cleared"})
}

// LatestSnapshot returns the most recent processed frame, elements, and context.
func (e *Engine) LatestSnapshot() (screen.Frame, []driver.Element, driver.DesktopContext) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.latestFrame, append([]driver.Element(nil), e.latestElems...), e.latestContext
}

// Steer redirects the running agent mid-flight: cancels only the pending
// unfinished commands of the active turn and starts the next turn with note.
func (e *Engine) Steer(note string) {
	note = strings.TrimSpace(note)
	if note == "" {
		return
	}
	if e.answerQuestion(note) {
		e.emit(Event{Type: "caption", Message: "You: " + note})
		return
	}
	// Pure filler ("uh, okay") never interrupts a run. Only the offline
	// heuristic is used here, so a real instruction is never dropped by a
	// model's guess.
	if v := decide.NewLocal().AddressedToAgent(context.Background(), note); !v.Yes {
		e.emit(Event{Type: "caption", Message: "Ignored filler: " + note})
		return
	}
	e.mu.Lock()
	if e.turnCancel != nil {
		e.turnCancel()
	}
	e.mu.Unlock()

	select {
	case e.steerCh <- note:
	default:
		// Drain stale steer message so latest human intent always wins.
		select {
		case <-e.steerCh:
		default:
		}
		e.steerCh <- note
	}
	e.emit(Event{Type: "caption", Message: "Steering: " + note})
}

// SteerAudio redirects the running agent mid-flight using a raw voice WAV utterance.
func (e *Engine) SteerAudio(wav []byte) {
	if len(wav) == 0 {
		return
	}
	e.mu.Lock()
	if e.turnCancel != nil {
		e.turnCancel()
	}
	e.mu.Unlock()

	select {
	case e.steerAudioCh <- wav:
	default:
		select {
		case <-e.steerAudioCh:
		default:
		}
		e.steerAudioCh <- wav
	}
	e.emit(Event{Type: "caption", Message: "Steering by voice…"})
}

// Stop immediately halts the active run and releases any held keys.
func (e *Engine) Stop(reason string) {
	e.mu.Lock()
	cancel := e.runCancel
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	_ = e.driver.ReleaseKeys(context.Background(), "")
	_ = e.driver.ClearOverlays(context.Background(), "")
	if banner, ok := e.driver.(interface{ SetStatusBanner(string, bool) }); ok {
		banner.SetStatusBanner("", false)
	}
	e.setState(StateStopped, defaultStr(reason, "Stopped by user"))
}

// ResolveConfirm answers a pending Allow/Deny safety prompt.
func (e *Engine) ResolveConfirm(confirmID string, allow bool) bool {
	e.mu.Lock()
	p, ok := e.confirmMap[confirmID]
	if ok {
		delete(e.confirmMap, confirmID)
	}
	e.mu.Unlock()
	if !ok {
		return false
	}
	p.ch <- allow
	return true
}

// Run executes a goal end-to-end until done, stopped, errored, or MaxSteps reached.
func (e *Engine) Run(ctx context.Context, goal string) (RunResult, error) {
	return e.runWithAudio(ctx, goal, nil)
}

// RunAudio executes a voice-captured goal (WAV bytes) directly through the multimodal brain.
func (e *Engine) RunAudio(ctx context.Context, wav []byte) (RunResult, error) {
	return e.runWithAudio(ctx, "Listen to the user's attached voice command (may be in Tunisian Derja, Arabic, French, or English) and execute it on the desktop.", wav)
}

func (e *Engine) runWithAudio(ctx context.Context, goal string, initialAudio []byte) (RunResult, error) {
	started := time.Now()
	runID := fmt.Sprintf("run-%d", started.UnixMilli())

	rec, err := trace.NewRecorder(e.cfg.TraceDir, runID)
	if err != nil {
		return RunResult{}, err
	}
	defer rec.Close()

	runCtx, endRun := context.WithCancelCause(ctx)
	runCancel := func() { endRun(context.Canceled) }
	defer runCancel()
	clock := newRunClock(e.cfg.RunTimeout, func() { endRun(errRunTimeout) })
	defer clock.stop()

	e.mu.Lock()
	e.runCancel = runCancel
	e.clock = clock
	e.hasAgentPos = false
	e.output = ""
	brain := e.brain
	history := append([]provider.HistoryTurn(nil), e.sessionHistory...)
	// Drain any leftover steer notifications
	for len(e.steerCh) > 0 {
		<-e.steerCh
	}
	for len(e.steerAudioCh) > 0 {
		<-e.steerAudioCh
	}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.runCancel = nil
		e.turnCancel = nil
		e.clock = nil
		e.latestRaw = nil
		e.mu.Unlock()
		_ = e.driver.ReleaseKeys(context.Background(), "")
	}()

	e.setState(StateRunning, "Starting: "+goal)
	rec.Record(trace.Event{Type: "run_start", Detail: goal})

	// Launch human mouse-takeover monitor in parallel
	if e.driver.Capabilities().MouseTakeover {
		go e.monitorMouseTakeover(runCtx)
	}

	// Instant shortcuts: simple, unambiguous requests run locally with no
	// model call. Each step still passes the mode check and the safety gate.
	if initialAudio == nil && e.cfg.InstantShortcuts {
		if plan, ok := instant.Match(goal); ok {
			if cmds, pErr := plan.Commands(); pErr == nil {
				rec.Record(trace.Event{Turn: 1, Type: "instant", Command: strings.Join(plan.Lines, " ; "), Detail: plan.Intent})
				e.emit(Event{Type: "instant", Turn: 1, Message: plan.Intent, Meta: map[string]any{"lines": plan.Lines}})
				res, rErr := e.runSteps(runCtx, runID, started, cmds, false, plan.Summary, rec)
				if rErr == nil {
					e.mu.Lock()
					e.sessionHistory = append(e.sessionHistory,
						provider.HistoryTurn{Role: "user", Text: "USER_GOAL: " + goal},
						provider.HistoryTurn{Role: "assistant", Text: strings.Join(plan.Lines, "\n")},
					)
					e.mu.Unlock()
				}
				return res, rErr
			}
		}
	}

	var pendingSteer string
	pendingAudio := initialAudio
	actionsRun := 0
	var circles progress
	var zoom *screen.Area // what to show in detail in the next turn
	answer, output := "", ""
	stuck, badReplies := 0, 0
	summary := ""
	turn := 0
	var check doneCheck
	badReply := false
	dropped := 0

	finish := func(s string, confirmed bool) (RunResult, error) {
		if modes.Mode(e.modeString()).Simulates() {
			s = dryRunSummary(s)
		} else if !confirmed {
			s = unconfirmedSummary(s)
		}
		e.setState(StateCompleted, s)
		rec.Record(trace.Event{Turn: turn, Type: "run_done", Detail: s})
		e.emit(Event{Type: "done", State: StateCompleted, Turn: turn, Message: s})
		return RunResult{
			RunID:      runID,
			State:      StateCompleted,
			Summary:    s,
			Turns:      turn,
			ActionsRun: actionsRun,
			Duration:   time.Since(started),
			Events:     rec.Events(),
		}, nil
	}
	fail := func(turn int, msg string, err error) (RunResult, error) {
		// The work was reported done and only the check of it failed: keep the
		// result and say that it was not confirmed.
		if check.pending() && runCtx.Err() == nil {
			rec.Record(trace.Event{Turn: turn, Type: "done_unconfirmed", Detail: msg})
			return finish(check.claim, false)
		}
		rec.Record(trace.Event{Turn: turn, Type: "run_error", Detail: msg})
		e.setState(StateError, msg)
		return RunResult{RunID: runID, State: StateError, Summary: msg, Turns: turn, ActionsRun: actionsRun, Duration: time.Since(started), Events: rec.Events()}, err
	}

	saveSession := func(h []provider.HistoryTurn) {
		if len(h) > 12 {
			h = h[len(h)-12:]
		}
		e.mu.Lock()
		e.sessionHistory = trimHistoryScreenshots(h, e.cfg.KeepScreenshots)
		e.mu.Unlock()
	}

	for turn = 1; turn <= e.cfg.MaxSteps; turn++ {
		if runCtx.Err() != nil {
			break
		}

		// Grab any mid-flight steering message or voice audio
		select {
		case s := <-e.steerCh:
			pendingSteer = s
			rec.Record(trace.Event{Turn: turn, Type: "mid_flight_steer", Detail: s})
		default:
		}
		select {
		case a := <-e.steerAudioCh:
			pendingAudio = a
			pendingSteer = "Listen to the user's attached steering voice command and update the plan."
			rec.Record(trace.Event{Turn: turn, Type: "mid_flight_steer", Detail: "voice audio"})
		default:
		}

		if pendingSteer != "" {
			check.reset() // new instructions: the old result no longer counts
			circles.reset()
			stuck = 0
		}
		if check.pending() {
			e.setLens(companion.Thinking, "Checking the result", -1, -1)
			if pendingAudio == nil {
				pendingAudio = initialAudio // a spoken goal exists only as audio
			}
		} else if turn > 1 {
			e.setLens(companion.Thinking, "Planning", -1, -1)
		}
		frame, elems, dctx, capErr := e.captureObservation(runCtx)
		if capErr != nil {
			if runCtx.Err() != nil {
				break
			}
			return fail(turn, "Couldn't capture the screen: "+capErr.Error(), capErr)
		}

		turnCtx, turnCancel := context.WithCancel(runCtx)
		e.mu.Lock()
		e.turnCancel = turnCancel
		e.mu.Unlock()

		e.mu.Lock()
		raw := e.latestRaw
		e.mu.Unlock()
		before := screen.NewThumb(raw)
		var zoomJPEG []byte
		zoomArea := ""
		shown := zoom
		if zoom != nil {
			if zoomJPEG, err = e.processor.Zoom(raw, *zoom); err == nil {
				zoomArea = fmt.Sprintf("%d,%d %d,%d", zoom.X1, zoom.Y1, zoom.X2, zoom.Y2)
			}
			zoom = nil
		}

		mode, speed := e.Preferences()
		turnIn := provider.TurnInput{
			Goal:           goal,
			History:        trimHistoryScreenshots(history, e.cfg.KeepScreenshots),
			ScreenshotJPEG: frame.JPEG,
			AudioWAV:       pendingAudio,
			Context:        dctx,
			Elements:       elems,
			SteeringNote:   pendingSteer,
			DoneClaim:      check.claim,
			BadReply:       badReply,
			Stuck:          stuck,
			Answer:         answer,
			Output:         output,
			ZoomJPEG:       zoomJPEG,
			ZoomArea:       zoomArea,
			NoCommands:     !e.cfg.Commands,
			Mode:           mode,
			Speed:          speed,
		}
		answer, output = "", ""
		pendingSteer = ""
		pendingAudio = nil
		badReply = false

		stream, sErr := brain.StreamTurn(turnCtx, turnIn)
		if sErr != nil {
			turnCancel()
			if runCtx.Err() != nil {
				break
			}
			var lost provider.Unreachable
			if errors.As(sErr, &lost) {
				rec.Record(trace.Event{Turn: turn, Type: "connection_lost", Detail: lost.Cause.Error()})
			}
			return fail(turn, sErr.Error(), sErr)
		}

		var executedLines []string
		var doneSummary string
		var mutating bool
		var quitting bool
		var steeredMidTurn bool
		var cutOff bool // the connection was lost during the answer

		// The model must keep sending: a silent stream would leave the run
		// hanging ("stuck"), so each wait is bounded.
		idle := time.NewTimer(e.streamIdle())
		var held []string // the second half of a line that held two commands
		for {
			var chunk provider.StreamChunk
			open := true
			if len(held) > 0 {
				chunk.Line, held = held[0], held[1:]
			} else {
				select {
				case chunk, open = <-stream:
				case <-idle.C:
					turnCancel()
					msg := fmt.Sprintf("The model stopped answering for %s. Try again, or pick another model.", e.streamIdle().Round(time.Second))
					return fail(turn, msg, errors.New(msg))
				}
				if parts := dsl.SplitGlued(chunk.Line); len(parts) > 1 {
					chunk.Line, held = parts[0], parts[1:]
				}
			}
			if !open {
				break
			}
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(e.streamIdle())
			if chunk.Err != nil {
				if errors.Is(chunk.Err, context.Canceled) && runCtx.Err() == nil {
					steeredMidTurn = true
					break
				}
				turnCancel()
				if runCtx.Err() != nil {
					break
				}
				var lost provider.Unreachable
				if errors.As(chunk.Err, &lost) && dropped < maxDropped {
					// The answer stopped in the middle. What it did so far is in the
					// history, so the next turn goes on from the new screen.
					dropped++
					cutOff = true
					rec.Record(trace.Event{Turn: turn, Type: "connection_lost", Detail: lost.Cause.Error()})
					break
				}
				return fail(turn, chunk.Err.Error(), chunk.Err)
			}
			if chunk.Done {
				break
			}
			if strings.TrimSpace(chunk.Line) == "" {
				continue
			}

			// Check if a steering redirection cancelled this turn
			if turnCtx.Err() != nil {
				if runCtx.Err() == nil {
					steeredMidTurn = true
				}
				break
			}

			cmd, pErr := dsl.ParseLine(chunk.Line)
			if errors.Is(pErr, dsl.ErrIgnorable) {
				continue
			}
			if pErr != nil {
				rec.Record(trace.Event{Turn: turn, Type: "dsl_parse_error", Command: chunk.Line, Detail: pErr.Error()})
				badReply = true
				continue
			}

			if cmd.Kind == dsl.CmdDone {
				doneSummary = defaultStr(cmd.Text, "Task completed")
				executedLines = append(executedLines, cmd.Raw)
				break
			}
			if cmd.Kind == dsl.CmdQuit {
				rec.Record(trace.Event{Turn: turn, Type: "quit", Command: cmd.Raw})
				e.requestQuit()
				doneSummary = "Closing Actilo"
				quitting = true
				executedLines = append(executedLines, cmd.Raw)
				break
			}

			if cmd.Kind == dsl.CmdAsk {
				note, aErr := e.ask(turnCtx, turn, cmd)
				if aErr != nil {
					steeredMidTurn = runCtx.Err() == nil
					break
				}
				answer = note
				rec.Record(trace.Event{Turn: turn, Type: "question", Command: cmd.Raw, Detail: note})
				executedLines = append(executedLines, cmd.Raw)
				break
			}

			ok, m, execErr := e.executeCommand(turnCtx, turn, cmd, elems, dctx, rec)
			if m {
				mutating = true
			}
			if out := e.takeOutput(); out != "" {
				output = out
			}
			if execErr != nil {
				if errors.Is(execErr, context.Canceled) && runCtx.Err() == nil {
					steeredMidTurn = true
					break
				}
				executedLines = append(executedLines, fmt.Sprintf("%s [ERROR: %v]", cmd.Raw, execErr))
				break
			}
			if ok {
				if cmd.Kind == dsl.CmdZoom {
					z := screen.NewArea(cmd.X, cmd.Y, cmd.X2, cmd.Y2)
					zoom = &z
				} else {
					actionsRun++
				}
				executedLines = append(executedLines, cmd.Raw)
			}
			if cmd.Kind.WaitsForResult() {
				break // what comes next depends on a result the model has not seen
			}
		}
		idle.Stop()
		turnCancel()

		if cutOff && len(executedLines) == 0 && runCtx.Err() == nil {
			// Nothing was done yet: ask again, with everything that came with it.
			pendingSteer, pendingAudio, answer, output = turnIn.SteeringNote, turnIn.AudioWAV, turnIn.Answer, turnIn.Output
			zoom, badReply = shown, turnIn.BadReply
			turn--
			continue
		}
		if !cutOff {
			dropped = 0
		}

		if doneSummary == "" && !steeredMidTurn && !cutOff && runCtx.Err() == nil {
			stuck = 0
			if len(executedLines) == 0 {
				if badReplies++; badReplies >= 3 {
					msg := "The model did not answer with commands that Actilo understands. Try again, or pick another model."
					return fail(turn, msg, errors.New(msg))
				}
			} else {
				badReplies = 0
				stuck = circles.record(strings.Join(executedLines, "\n"), before)
				if circles.hopeless(stuck) {
					return fail(turn, "Stopped: the same steps were repeated without progress, and no other way was found.", errors.New("repeated steps"))
				}
				if stuck > 0 {
					rec.Record(trace.Event{Turn: turn, Type: "stuck", Detail: fmt.Sprintf("tried %d times", stuck+1)})
				}
			}
		}

		history = append(history,
			provider.HistoryTurn{Role: "user", Text: provider.FormatObservation(turnIn), Brief: provider.FormatBrief(turnIn), ScreenshotJPEG: frame.JPEG},
			provider.HistoryTurn{Role: "assistant", Text: defaultStr(strings.Join(executedLines, "\n"), "(no command was run)")},
		)

		if mutating {
			if check.pending() {
				rec.Record(trace.Event{Turn: turn, Type: "done_rejected", Detail: check.claim})
			}
			check.acted()
		}
		if doneSummary != "" && !steeredMidTurn {
			verdict := doneConfirmed
			if e.cfg.VerifyDone && !quitting {
				verdict = check.claimDone(doneSummary, turn >= e.cfg.MaxSteps)
			}
			if verdict != doneNeedsCheck {
				saveSession(history)
				if verdict == doneUnconfirmed {
					rec.Record(trace.Event{Turn: turn, Type: "done_unconfirmed", Detail: doneSummary})
				}
				return finish(doneSummary, verdict == doneConfirmed)
			}
			rec.Record(trace.Event{Turn: turn, Type: "done_check", Detail: doneSummary})
		}

		if mutating && runCtx.Err() == nil && !steeredMidTurn {
			e.waitForScreenSettle(runCtx, frame.Signature)
		}
	}

	if errors.Is(context.Cause(runCtx), errRunTimeout) {
		msg := fmt.Sprintf("Stopped after %s without finishing.", e.cfg.RunTimeout.Round(time.Second))
		saveSession(history)
		return fail(turn, msg, errors.New(msg))
	}
	finalState := StateStopped
	if runCtx.Err() == nil && turn > e.cfg.MaxSteps {
		summary = fmt.Sprintf("Stopped after %d steps without finishing.", e.cfg.MaxSteps)
	} else if summary == "" {
		summary = "Stopped"
	}
	e.setState(finalState, summary)
	saveSession(history)
	return RunResult{
		RunID:      runID,
		State:      finalState,
		Summary:    summary,
		Turns:      minInt(turn, e.cfg.MaxSteps),
		ActionsRun: actionsRun,
		Duration:   time.Since(started),
		Events:     rec.Events(),
	}, runCtx.Err()
}

func (e *Engine) captureObservation(ctx context.Context) (screen.Frame, []driver.Element, driver.DesktopContext, error) {
	rawImg, err := e.driver.Capture(ctx)
	if err != nil {
		return screen.Frame{}, nil, driver.DesktopContext{}, fmt.Errorf("capture screen: %w", err)
	}
	frame, err := e.processor.Process(rawImg)
	if err != nil {
		return screen.Frame{}, nil, driver.DesktopContext{}, fmt.Errorf("process screen: %w", err)
	}
	dctx, err := e.driver.Context(ctx)
	if err != nil {
		dctx = driver.DesktopContext{ScreenWidth: frame.RawWidth, ScreenHeight: frame.RawHeight}
	}
	if dctx.ScreenWidth <= 0 {
		dctx.ScreenWidth = frame.RawWidth
	}
	if dctx.ScreenHeight <= 0 {
		dctx.ScreenHeight = frame.RawHeight
	}
	elems, elemsErr := e.driver.Elements(ctx, e.cfg.RedactPasswords)

	e.mu.Lock()
	e.latestFrame = frame
	e.latestRaw = rawImg
	e.latestElems = elems
	e.elemsErr = elemsErr
	e.latestContext = dctx
	e.mu.Unlock()

	e.emit(Event{Type: "frame", Meta: map[string]any{"width": frame.ScaledWidth, "height": frame.ScaledHeight, "bytes": len(frame.JPEG)}})
	return frame, elems, dctx, nil
}

func (e *Engine) executeCommand(
	ctx context.Context,
	turn int,
	cmd dsl.Command,
	elems []driver.Element,
	dctx driver.DesktopContext,
	rec *trace.Recorder,
) (executed bool, mutating bool, err error) {
	modeStr, prefSpeed := e.Preferences()
	mode := modes.Mode(modeStr)
	if mode == modes.Guide && isMutatingKind(cmd.Kind) {
		rec.Record(trace.Event{Turn: turn, Type: "safety_blocked", Command: cmd.Raw, Detail: "Blocked in Guide-Only mode"})
		e.emit(Event{Type: "safety_blocked", Turn: turn, Command: cmd.Raw, Message: "Guide-Only mode prevented mutating action"})
		return false, false, fmt.Errorf("guide-only mode blocks mutating command %s", cmd.Kind)
	}
	e.mu.Lock()
	readErr := e.elemsErr
	e.mu.Unlock()
	dec := gate.CheckRead(ctx, e.policy, e.currentDecider(), cmd, elems, readErr)
	if cmd.Kind == dsl.CmdMove && cmd.Speed == "" {
		cmd.Speed = prefSpeed
	}
	if dec.Blocked {
		rec.Record(trace.Event{Turn: turn, Type: "safety_blocked", Command: cmd.Raw, Detail: dec.Reason})
		e.emit(Event{Type: "safety_blocked", Turn: turn, Command: cmd.Raw, Message: dec.Reason})
		return false, false, fmt.Errorf("blocked by safety policy (%s): %s", dec.RuleID, dec.Reason)
	}

	if v := dec.Lane; v != nil {
		rec.Record(trace.Event{Turn: turn, Type: "decider_risk", Command: cmd.Raw, Detail: v.Source + ": " + v.Reason, Meta: map[string]any{"score": v.Score}})
	}

	// Dry run: show where the step would act, never touch the desktop.
	if mode.Simulates() && (isMutatingKind(cmd.Kind) || cmd.Kind == dsl.CmdMove) {
		detail := "Would run"
		if dec.NeedsConfirm {
			detail = "Would ask first: " + dec.Reason
		}
		tx, ty := targetOf(cmd, elems)
		if tx > 0 || ty > 0 {
			_ = e.driver.AddOverlay(ctx, driver.OverlayShape{ID: fmt.Sprintf("dry-run-%d", turn), Kind: "point", X: tx, Y: ty, Color: "#7c5cff", Text: "Dry run: " + string(cmd.Kind)})
		}
		rec.Record(trace.Event{Turn: turn, Type: "dry_run", Command: cmd.Raw, Detail: detail})
		e.emit(Event{Type: "preview", Turn: turn, Command: cmd.Raw, Message: detail, X: tx, Y: ty})
		e.setLens(companion.DryRun, companion.Describe(cmd, labelOf(elems), true), lensX(tx, ty), ty)
		return true, false, nil
	}

	// Background: pointer-only moves are skipped so the user keeps the pointer.
	if mode.RestoresPointer() && cmd.Kind == dsl.CmdMove {
		rec.Record(trace.Event{Turn: turn, Type: "background_skip", Command: cmd.Raw})
		return true, false, nil
	}

	if dec.NeedsConfirm {
		if e.nobodyThere() {
			rec.Record(trace.Event{Turn: turn, Type: "confirm_denied", Command: cmd.Raw, Detail: "nobody can approve here"})
			e.emit(Event{Type: "safety_blocked", Turn: turn, Command: cmd.Raw, Message: dec.Reason + ". Nobody can approve it here"})
			return false, false, fmt.Errorf("%q needs an approval, and nobody can give it here", cmd.Raw)
		}
		rec.Record(trace.Event{Turn: turn, Type: "confirm_requested", Command: cmd.Raw, Detail: dec.Reason})
		allowed, cErr := e.awaitConfirmation(ctx, turn, cmd, elems, dec.Reason)
		if cErr != nil {
			return false, false, cErr
		}
		if !allowed {
			rec.Record(trace.Event{Turn: turn, Type: "confirm_denied", Command: cmd.Raw})
			return false, false, fmt.Errorf("user denied %q", cmd.Raw)
		}
		rec.Record(trace.Event{Turn: turn, Type: "confirm_allowed", Command: cmd.Raw})
	}

	stepStart := time.Now()
	w, h := dctx.ScreenWidth, dctx.ScreenHeight

	// Tell every renderer what is happening, in plain words.
	switch {
	case isMutatingKind(cmd.Kind) || cmd.Kind == dsl.CmdMove:
		tx, ty := targetOf(cmd, elems)
		e.setLens(companion.Working, companion.Describe(cmd, labelOf(elems), false), lensX(tx, ty), ty)
	case mode == modes.Guide && isOverlayKind(cmd.Kind):
		e.setLens(companion.Guide, companion.Describe(cmd, labelOf(elems), false), lensX(cmd.X, cmd.Y), cmd.Y)
	}

	// Background: remember the user's pointer and put it back afterwards.
	if mode.RestoresPointer() && movesPointer(cmd) {
		if orig, perr := e.driver.CursorPosition(ctx); perr == nil {
			defer func() {
				e.setAgentMoving(true, orig.X, orig.Y)
				_ = e.driver.MoveMouse(context.Background(), orig.X, orig.Y, "fast")
				e.setAgentMoving(false, orig.X, orig.Y)
			}()
		}
	}

	switch cmd.Kind {
	case dsl.CmdClick, dsl.CmdDoubleClick, dsl.CmdRightClick:
		mutating = true
		px, py := screen.MapNormalized(cmd.X, cmd.Y, w, h)
		e.setAgentMoving(true, px, py)
		err = e.driver.Click(ctx, px, py, cmd.Button, cmd.Count)
		e.setAgentMoving(false, px, py)

	case dsl.CmdClickElement:
		mutating = true
		var found *driver.Element
		for i := range elems {
			if elems[i].ID == cmd.ElementID {
				found = &elems[i]
				break
			}
		}
		if found == nil {
			return false, false, fmt.Errorf("element %d not found", cmd.ElementID)
		}
		px, py := screen.MapNormalized(found.X, found.Y, w, h)
		e.setAgentMoving(true, px, py)
		err = driver.ClickElement(ctx, e.driver, *found, px, py)
		e.setAgentMoving(false, px, py)

	case dsl.CmdMove:
		var px, py int
		if cmd.Relative {
			cur, perr := e.driver.CursorPosition(ctx)
			if perr != nil {
				return false, false, perr
			}
			px = cur.X + cmd.DeltaX
			py = cur.Y + cmd.DeltaY
		} else {
			px, py = screen.MapNormalized(cmd.X, cmd.Y, w, h)
		}
		e.setAgentMoving(true, px, py)
		err = e.driver.MoveMouse(ctx, px, py, cmd.Speed)
		e.setAgentMoving(false, px, py)

	case dsl.CmdDrag:
		mutating = true
		x1, y1 := screen.MapNormalized(cmd.X, cmd.Y, w, h)
		x2, y2 := screen.MapNormalized(cmd.X2, cmd.Y2, w, h)
		path := []driver.Point{{X: x1, Y: y1}, {X: x2, Y: y2}}
		for _, p := range cmd.More {
			x2, y2 = screen.MapNormalized(p[0], p[1], w, h)
			path = append(path, driver.Point{X: x2, Y: y2})
		}
		e.setAgentMoving(true, x2, y2)
		err = driver.DragPath(ctx, e.driver, path, cmd.Button)
		e.setAgentMoving(false, x2, y2)

	case dsl.CmdScroll:
		mutating = true
		px, py := 0, 0
		if cmd.X > 0 || cmd.Y > 0 {
			px, py = screen.MapNormalized(cmd.X, cmd.Y, w, h)
		}
		if px > 0 || py > 0 {
			e.setAgentMoving(true, px, py)
		}
		err = e.driver.Scroll(ctx, px, py, cmd.Direction, cmd.Count)
		if px > 0 || py > 0 {
			// Drivers move the pointer to the target first. Keep where it
			// really is, or the takeover check takes the move for the user's.
			if cur, perr := e.driver.CursorPosition(ctx); perr == nil {
				px, py = cur.X, cur.Y
			}
			e.setAgentMoving(false, px, py)
		}

	case dsl.CmdType:
		mutating = true
		err = e.driver.TypeText(ctx, cmd.Text)

	case dsl.CmdPress:
		mutating = true
		err = e.driver.PressKey(ctx, cmd.Keys, cmd.Count)

	case dsl.CmdHold:
		mutating = true
		err = e.driver.HoldKey(ctx, cmd.Keys)

	case dsl.CmdRelease:
		err = e.driver.ReleaseKeys(ctx, cmd.Keys)

	case dsl.CmdOpen:
		mutating = true
		err = e.driver.OpenApp(ctx, cmd.Text)

	case dsl.CmdURL:
		mutating = true
		err = e.driver.OpenURL(ctx, cmd.Text)

	case dsl.CmdZoom:
		e.setLens(companion.Thinking, "Looking closer", -1, -1)

	case dsl.CmdAsk:
		_, err = e.ask(ctx, turn, cmd) // in a routine nobody reads the answer, but the step still waits

	case dsl.CmdRun, dsl.CmdRead, dsl.CmdWrite:
		mutating = cmd.Kind != dsl.CmdRead
		var out string
		if out, err = e.workOnFiles(ctx, cmd); err == nil {
			rec.Record(trace.Event{Turn: turn, Type: "command_output", Command: cmd.Raw, Detail: shorten(out)})
		}

	case dsl.CmdWait:
		select {
		case <-time.After(time.Duration(cmd.Duration) * time.Millisecond):
		case <-ctx.Done():
			err = ctx.Err()
		}

	case dsl.CmdPoint, dsl.CmdRect, dsl.CmdCircle, dsl.CmdArrow, dsl.CmdLabel:
		err = e.driver.AddOverlay(ctx, driver.OverlayShape{
			ID:     cmd.OverlayID,
			Kind:   string(cmd.Kind),
			X:      cmd.X,
			Y:      cmd.Y,
			X2:     cmd.X2,
			Y2:     cmd.Y2,
			Radius: cmd.Radius,
			Color:  cmd.Color,
			Text:   cmd.Text,
		})

	case dsl.CmdClear:
		err = e.driver.ClearOverlays(ctx, cmd.OverlayID)

	case dsl.CmdQuit:
		e.requestQuit()

	case dsl.CmdSay:
		if banner, ok := e.driver.(interface{ SetStatusBanner(string, bool) }); ok {
			banner.SetStatusBanner(cmd.Text, false)
		}
		e.emit(Event{Type: "caption", Turn: turn, Message: cmd.Text})
	}

	latMs := time.Since(stepStart).Milliseconds()
	if err != nil && ctx.Err() == nil {
		e.setLens(companion.Error, companion.ErrorCaption(err), -1, -1)
	}
	if err != nil {
		rec.Record(trace.Event{Turn: turn, Type: "action_err", Command: cmd.Raw, Detail: err.Error(), LatencyMs: latMs})
		return false, mutating, err
	}

	rec.Record(trace.Event{Turn: turn, Type: "action_ok", Command: cmd.Raw, LatencyMs: latMs})
	e.emit(Event{Type: "action", Turn: turn, Command: cmd.Raw, LatencyMs: latMs})
	return true, mutating, nil
}

// workOnFiles runs an approved run, read or write command and keeps what came
// out of it for the model.
func (e *Engine) workOnFiles(ctx context.Context, cmd dsl.Command) (out string, err error) {
	switch cmd.Kind {
	case dsl.CmdRun:
		out, err = workspace.Run(ctx, cmd.Text)
	case dsl.CmdRead:
		out, err = workspace.Read(cmd.Path)
	default:
		out, err = workspace.Write(cmd.Path, cmd.Text)
	}
	if out != "" {
		e.mu.Lock()
		e.output = out
		e.mu.Unlock()
	}
	return out, err
}

func (e *Engine) takeOutput() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.output
	e.output = ""
	return out
}

// shorten keeps the start of a result for the trace.
func shorten(s string) string {
	if r := []rune(s); len(r) > 500 {
		return string(r[:500]) + " [...]"
	}
	return s
}

func (e *Engine) awaitConfirmation(
	ctx context.Context,
	turn int,
	cmd dsl.Command,
	elems []driver.Element,
	reason string,
) (bool, error) {
	confirmID := fmt.Sprintf("cfm-%d-%d", turn, time.Now().UnixNano())
	p := &confirmPending{ch: make(chan bool, 1)}

	e.mu.Lock()
	e.confirmMap[confirmID] = p
	clock := e.clock
	e.mu.Unlock()
	clock.pause()
	defer clock.resume()
	defer func() {
		e.mu.Lock()
		delete(e.confirmMap, confirmID)
		e.mu.Unlock()
		_ = e.driver.ClearOverlays(context.Background(), "safety-target")
	}()

	tx, ty := cmd.X, cmd.Y
	if cmd.Kind == dsl.CmdClickElement {
		for _, el := range elems {
			if el.ID == cmd.ElementID {
				tx, ty = el.X, el.Y
				break
			}
		}
	}
	if tx > 0 || ty > 0 {
		_ = e.driver.AddOverlay(ctx, driver.OverlayShape{
			ID:    "safety-target",
			Kind:  "point",
			X:     tx,
			Y:     ty,
			Color: "#f59e0b",
			Text:  "Pending Approval",
		})
	}

	timeout := e.cfg.ConfirmTimeout
	switch {
	case cmd.Kind == dsl.CmdConfirm && cmd.Duration > 0:
		timeout = time.Duration(cmd.Duration) * time.Millisecond
	case cmd.Kind == dsl.CmdRun, cmd.Kind == dsl.CmdRead, cmd.Kind == dsl.CmdWrite:
		timeout = max(timeout, readingTime) // there is something to read first
	}

	e.setState(StateAwaitingReview, reason)
	e.setLens(companion.Approval, companion.Caption("Needs your OK · "+companion.Describe(cmd, labelOf(elems), false)), lensX(tx, ty), ty)
	if banner, ok := e.driver.(interface{ SetStatusBanner(string, bool) }); ok {
		banner.SetStatusBanner("⚠ Approval required: "+reason, true)
	}
	e.emit(Event{
		Type:      "confirm_request",
		State:     StateAwaitingReview,
		Turn:      turn,
		ConfirmID: confirmID,
		Command:   cmd.Raw,
		Message:   reason,
		X:         tx,
		Y:         ty,
		Meta:      map[string]any{"seconds": timeout.Seconds()},
	})

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case allow := <-p.ch:
		e.backToWork()
		if banner, ok := e.driver.(interface{ SetStatusBanner(string, bool) }); ok {
			banner.SetStatusBanner("", false)
		}
		return allow, nil
	case <-timer.C:
		e.backToWork()
		if banner, ok := e.driver.(interface{ SetStatusBanner(string, bool) }); ok {
			banner.SetStatusBanner("", false)
		}
		return false, fmt.Errorf("confirmation timed out after %s", timeout)
	case <-ctx.Done():
		if banner, ok := e.driver.(interface{ SetStatusBanner(string, bool) }); ok {
			banner.SetStatusBanner("", false)
		}
		return false, ctx.Err()
	}
}

// readingTime is how long a command line or file stays open for approval.
const readingTime = 2 * time.Minute

func (e *Engine) waitForScreenSettle(ctx context.Context, beforeSig uint64) {
	deadline := time.Now().Add(e.cfg.SettleTimeout)
	poll := e.cfg.SettlePollInterval
	if poll <= 0 {
		poll = 90 * time.Millisecond
	}
	quietNeeded := e.cfg.SettleQuietWindow
	if quietNeeded <= 0 {
		quietNeeded = 300 * time.Millisecond
	}

	prevSig := beforeSig
	quietSince := time.Time{}
	sawChange := false

	for time.Now().Before(deadline) {
		select {
		case <-time.After(poll):
		case <-ctx.Done():
			return
		}
		img, err := e.driver.Capture(ctx)
		if err != nil {
			return
		}
		curSig := screen.ComputeDHash(img)
		if screen.HammingDistance(curSig, prevSig) > 2 {
			sawChange = true
			prevSig = curSig
			quietSince = time.Now()
			continue
		}
		if sawChange {
			if quietSince.IsZero() {
				quietSince = time.Now()
			}
			if time.Since(quietSince) >= quietNeeded {
				return
			}
		} else if time.Since(deadline.Add(-e.cfg.SettleTimeout)) >= quietNeeded {
			// Screen did not visually change (e.g. keystroke in non-visual buffer)
			return
		}
	}
}

func (e *Engine) monitorMouseTakeover(ctx context.Context) {
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.mu.Lock()
			moving := e.agentMoving
			hasPos := e.hasAgentPos
			last := e.lastAgentPos
			state := e.state
			e.mu.Unlock()

			if moving || !hasPos || state != StateRunning {
				continue
			}

			cur, err := e.driver.CursorPosition(ctx)
			if err != nil {
				continue
			}
			dist := math.Hypot(float64(cur.X-last.X), float64(cur.Y-last.Y))
			if dist > float64(e.cfg.MouseTakeoverPx) {
				e.setLens(companion.Handoff, "You have control", -1, -1)
				e.Stop("You moved the mouse. Control is back with you.")
				return
			}
		}
	}
}

func (e *Engine) setAgentMoving(moving bool, px, py int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.agentMoving = moving
	e.lastAgentPos = driver.Point{X: px, Y: py}
	e.hasAgentPos = true
}

func (e *Engine) setState(st RunState, msg string) {
	e.mu.Lock()
	e.state = st
	e.mu.Unlock()
	e.emit(Event{Type: "state", State: st, Message: msg})
	switch st {
	case StateRunning:
		if msg != "" {
			e.setLens(companion.Thinking, "Planning", -1, -1)
		}
	case StateCompleted:
		if modes.Mode(e.modeString()).Simulates() {
			e.setLens(companion.Done, "Dry run: nothing changed", -1, -1)
		} else {
			e.setLens(companion.Done, "Done", -1, -1)
		}
	case StateError:
		e.setLens(companion.Error, companion.Caption(msg), -1, -1)
	case StateStopped:
		if e.Lens() != companion.Handoff {
			e.setLens(companion.Idle, "", -1, -1)
		}
	}
}

// Lens returns the current companion state.
func (e *Engine) Lens() companion.State {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lensState == "" {
		return companion.Idle
	}
	return e.lensState
}

// setLens updates the on-screen companion (the Actilo Lens) for every
// renderer: it emits a "companion" event for the HUD, pill and SDKs, and
// tells the driver when it draws its own overlay. x and y are the 0..1000
// target, or -1 when unchanged. Done and Handoff return to Idle by themselves.
func (e *Engine) setLens(st companion.State, caption string, x, y int) {
	e.mu.Lock()
	if e.lensState == st && e.lensCaption == caption && x < 0 {
		e.mu.Unlock()
		return
	}
	e.lensState, e.lensCaption = st, caption
	e.lensGen++
	gen := e.lensGen
	e.mu.Unlock()

	ev := Event{Type: "companion", Message: caption, Meta: map[string]any{"state": string(st)}}
	if x >= 0 && y >= 0 {
		ev.X, ev.Y = x, y
		ev.Meta["has_target"] = true
	}
	e.emit(ev)
	if r, ok := e.driver.(interface{ SetCompanion(state, caption string) }); ok {
		r.SetCompanion(string(st), caption)
	}
	if st == companion.Done || st == companion.Handoff {
		delay := 2600 * time.Millisecond
		if st == companion.Handoff {
			delay = 3200 * time.Millisecond
		}
		time.AfterFunc(delay, func() {
			e.mu.Lock()
			still := e.lensGen == gen
			e.mu.Unlock()
			if still {
				e.setLens(companion.Idle, "", -1, -1)
			}
		})
	}
}

func (e *Engine) emit(ev Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for ch := range e.subscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}

func trimHistoryScreenshots(history []provider.HistoryTurn, keep int) []provider.HistoryTurn {
	if len(history) == 0 {
		return nil
	}
	out := make([]provider.HistoryTurn, len(history))
	copy(out, history)

	kept := 0
	for i := len(out) - 1; i >= 0; i-- {
		if len(out[i].ScreenshotJPEG) > 0 {
			if kept >= keep {
				out[i].ScreenshotJPEG = nil
				if out[i].Brief != "" {
					out[i].Text = out[i].Brief
				}
			} else {
				kept++
			}
		}
	}
	return out
}

func defaultStr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// RunScript replays a fixed list of commands (a saved routine). Each step
// gets a fresh observation and goes through the mode check and the safety
// gate, so every confirmation is asked again.
func (e *Engine) RunScript(ctx context.Context, name string, cmds []dsl.Command) (RunResult, error) {
	started := time.Now()
	runID := fmt.Sprintf("run-%d", started.UnixMilli())
	rec, err := trace.NewRecorder(e.cfg.TraceDir, runID)
	if err != nil {
		return RunResult{}, err
	}
	defer rec.Close()

	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	e.mu.Lock()
	e.runCancel = runCancel
	e.hasAgentPos = false
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.runCancel = nil
		e.mu.Unlock()
		_ = e.driver.ReleaseKeys(context.Background(), "")
	}()

	e.setState(StateRunning, "Routine: "+name)
	rec.Record(trace.Event{Type: "run_start", Detail: "routine " + name})
	if e.driver.Capabilities().MouseTakeover {
		go e.monitorMouseTakeover(runCtx)
	}
	return e.runSteps(runCtx, runID, started, cmds, true, "Routine "+name+" finished", rec)
}

// runSteps executes commands in order. fresh captures a new observation
// before each step and waits for the screen to settle after mutating steps.
func (e *Engine) runSteps(ctx context.Context, runID string, started time.Time, cmds []dsl.Command, fresh bool, summary string, rec *trace.Recorder) (RunResult, error) {
	fail := func(st RunState, msg string, actions int, err error) (RunResult, error) {
		e.setState(st, msg)
		return RunResult{RunID: runID, State: st, Summary: msg, Turns: 1, ActionsRun: actions, Duration: time.Since(started), Events: rec.Events()}, err
	}
	frame, elems, dctx, err := e.captureObservation(ctx)
	if err != nil {
		return fail(StateError, err.Error(), 0, err)
	}
	actions := 0
	for i, cmd := range cmds {
		if ctx.Err() != nil {
			return fail(StateStopped, "Stopped", actions, ctx.Err())
		}
		if fresh && i > 0 {
			if frame, elems, dctx, err = e.captureObservation(ctx); err != nil {
				return fail(StateError, err.Error(), actions, err)
			}
		}
		if cmd.Kind == dsl.CmdDone {
			if cmd.Text != "" {
				summary = cmd.Text
			}
			break
		}
		ok, mutating, xErr := e.executeCommand(ctx, 1, cmd, elems, dctx, rec)
		if xErr != nil {
			if ctx.Err() != nil {
				return fail(StateStopped, "Stopped", actions, ctx.Err())
			}
			return fail(StateError, fmt.Sprintf("Step %d (%s) failed: %v", i+1, cmd.Raw, xErr), actions, xErr)
		}
		if ok {
			actions++
		}
		if fresh && mutating {
			e.waitForScreenSettle(ctx, frame.Signature)
		}
	}
	if modes.Mode(e.modeString()).Simulates() {
		summary = dryRunSummary(summary)
	}
	e.setState(StateCompleted, summary)
	rec.Record(trace.Event{Turn: 1, Type: "run_done", Detail: summary})
	e.emit(Event{Type: "done", State: StateCompleted, Turn: 1, Message: summary})
	return RunResult{RunID: runID, State: StateCompleted, Summary: summary, Turns: 1, ActionsRun: actions, Duration: time.Since(started), Events: rec.Events()}, nil
}

// maxDropped is how many answers in a row may be cut off by the network before
// the run ends.
const maxDropped = 3

func (e *Engine) streamIdle() time.Duration {
	if e.cfg.StreamIdleTimeout > 0 {
		return e.cfg.StreamIdleTimeout
	}
	return 45 * time.Second
}

// dryRunSummary states plainly that nothing happened. The model often
// writes its summary as if it had acted ("Opened the Camera app").
func dryRunSummary(plan string) string {
	plan = strings.TrimSpace(plan)
	if plan == "" {
		return "Dry run, nothing was changed."
	}
	return "Dry run, nothing was changed. Plan: " + plan
}

func (e *Engine) modeString() string {
	m, _ := e.Preferences()
	return m
}

// targetOf returns the 0..1000 point a command acts on, if any.
func targetOf(cmd dsl.Command, elems []driver.Element) (int, int) {
	if cmd.Kind == dsl.CmdClickElement {
		for _, el := range elems {
			if el.ID == cmd.ElementID {
				return el.X, el.Y
			}
		}
		return 0, 0
	}
	return cmd.X, cmd.Y
}

// labelOf resolves element labels for companion captions.
func labelOf(elems []driver.Element) companion.ElementLabel {
	return func(id int) (string, bool) {
		for _, el := range elems {
			if el.ID == id {
				return el.Label, true
			}
		}
		return "", false
	}
}

// lensX returns x, or -1 when the command has no on-screen target.
func lensX(x, y int) int {
	if x <= 0 && y <= 0 {
		return -1
	}
	return x
}

func isOverlayKind(k dsl.Kind) bool {
	switch k {
	case dsl.CmdPoint, dsl.CmdRect, dsl.CmdCircle, dsl.CmdArrow, dsl.CmdLabel:
		return true
	}
	return false
}

func movesPointer(cmd dsl.Command) bool {
	switch cmd.Kind {
	case dsl.CmdClick, dsl.CmdDoubleClick, dsl.CmdRightClick, dsl.CmdClickElement, dsl.CmdDrag:
		return true
	case dsl.CmdScroll:
		return cmd.X > 0 || cmd.Y > 0
	}
	return false
}

func isMutatingKind(k dsl.Kind) bool {
	switch k {
	case dsl.CmdClick, dsl.CmdDoubleClick, dsl.CmdRightClick, dsl.CmdClickElement,
		dsl.CmdDrag, dsl.CmdScroll, dsl.CmdType, dsl.CmdPress, dsl.CmdHold,
		dsl.CmdOpen, dsl.CmdURL, dsl.CmdRun, dsl.CmdRead, dsl.CmdWrite:
		return true
	default:
		return false
	}
}
