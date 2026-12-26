package mcp

import (
	"context"
	"errors"
	"image"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/HosniBelfeki/actilo/internal/companion"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/modes"
	"github.com/HosniBelfeki/actilo/internal/screen"
)

const (
	// stopPause is how long acting tools stay refused after the user stops the
	// agent, so an agent that simply tries again does not take over at once.
	stopPause = 10 * time.Second
	// stopReach is how long after a call the user can still stop the agent. It
	// matches the time the presence layer stays on the screen.
	stopReach = 12 * time.Second

	maxAgentName = 28
)

var (
	errStopKey   = errors.New("the user pressed Esc twice")
	errStopMouse = driver.ErrUserTookOver
)

// session is the control one MCP client has over the desktop: its name for
// the user, the call that is running, and whether the user stopped it.
type session struct {
	mu          sync.Mutex
	agent       string
	cancel      context.CancelCauseFunc // of the running call, nil between calls
	lastCall    time.Time
	pausedUntil time.Time
	pausedBy    error
	blocked     string             // why the last step was refused, for the user
	rest        *driver.Point      // where the agent left the mouse, nil before it acted
	unwatch     context.CancelFunc // ends the watch of the mouse between two calls
}

// StopByUser ends the running call and refuses new actions for a moment. It
// does nothing when no agent has used the desktop lately.
func (s *Server) StopByUser() {
	if s.stop(errStopKey, time.Now()) {
		s.showStopped()
	}
}

func (s *Server) stop(cause error, now time.Time) bool {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	if s.sess.cancel == nil && now.Sub(s.sess.lastCall) > stopReach {
		return false
	}
	if s.sess.cancel != nil {
		s.sess.cancel(cause)
	}
	s.sess.pausedUntil, s.sess.pausedBy = now.Add(stopPause), cause
	return true
}

// paused returns why acting is refused right now, or nil.
func (s *Server) paused(now time.Time) error {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	if now.Before(s.sess.pausedUntil) {
		return s.sess.pausedBy
	}
	return nil
}

// begin marks a call as running. end must be called when it returns.
func (s *Server) begin(ctx context.Context) (callCtx context.Context, end func()) {
	callCtx, cancel := context.WithCancelCause(ctx)
	s.sess.mu.Lock()
	s.sess.cancel = cancel
	if s.sess.unwatch != nil {
		s.sess.unwatch()
		s.sess.unwatch = nil
	}
	s.sess.mu.Unlock()
	return callCtx, func() {
		s.sess.mu.Lock()
		s.sess.cancel = nil
		s.sess.lastCall = time.Now()
		s.sess.mu.Unlock()
		cancel(nil)
	}
}

// userStop returns the reason when the user, and not a failure, ended a call.
func userStop(ctx context.Context, err error) error {
	if errors.Is(err, driver.ErrUserTookOver) {
		return errStopMouse
	}
	if cause := context.Cause(ctx); errors.Is(cause, errStopKey) || errors.Is(cause, errStopMouse) {
		return cause
	}
	return nil
}

// runTool runs one tool call as the visible, stoppable work of the agent.
func (s *Server) runTool(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	acts := name == "desktop_act" || name == "desktop_task"
	if acts {
		if cause := s.paused(time.Now()); cause != nil {
			return nil, errors.New(stoppedMessage(cause, nil))
		}
	}
	outer := ctx
	ctx, end := s.begin(ctx)
	defer func() {
		if acts {
			s.noteRest(outer)
		}
		end()
		s.watchBetweenCalls(outer)
	}()
	if name == "desktop_snapshot" || name == "desktop_elements" {
		s.show(driver.PresenceView{State: s.presenceState(), Active: true, Caption: "Looking at your screen"})
	}
	res, err := s.callTool(ctx, name, args)
	s.settle()
	return res, err
}

// settle shows what the user should know between two calls.
func (s *Server) settle() {
	if s.paused(time.Now()) != nil {
		s.showStopped()
		return
	}
	s.sess.mu.Lock()
	blocked := s.sess.blocked
	s.sess.blocked = ""
	s.sess.mu.Unlock()
	if blocked != "" {
		s.show(driver.PresenceView{State: driver.PresenceBlocked, Caption: blocked})
		return
	}
	s.show(driver.PresenceView{State: s.presenceState(), Caption: "Deciding the next step"})
}

func (s *Server) showStopped() {
	s.show(driver.PresenceView{State: driver.PresenceStopped, Caption: s.agentName() + " was stopped"})
}

// noteBlocked keeps the reason of a refused step for the end of the call.
func (s *Server) noteBlocked(reason string) {
	s.sess.mu.Lock()
	s.sess.blocked = companion.Caption(reason)
	s.sess.mu.Unlock()
}

// runStep runs one command. The driver watches the mouse while it glides to a
// target; for everything else it is watched here.
func (s *Server) runStep(ctx context.Context, cmd dsl.Command, elems []driver.Element, dctx driver.DesktopContext) error {
	if !movesMouse(cmd.Kind) {
		defer s.watchMouse(ctx)()
	}
	return s.execDirect(ctx, cmd, elems, dctx)
}

// stoppedMessage tells the agent what happened and what to do about it.
func stoppedMessage(cause error, done []string) string {
	msg := "Stopped: " + cause.Error() + ".\n"
	if len(done) > 0 {
		msg += "Finished before the stop:\n" + strings.Join(done, "\n") + "\n"
	}
	return msg + "Do not go on by yourself. Tell the user where you stopped, and ask before using the computer again."
}

// watchMouse cancels the call when the user moves the mouse while the agent
// types, presses keys or waits, when the agent does not move it itself.
func (s *Server) watchMouse(ctx context.Context) (stop func()) {
	start, err := s.drv.CursorPosition(ctx)
	if err != nil || !s.drv.Capabilities().MouseTakeover {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				cur, err := s.drv.CursorPosition(ctx)
				if err == nil && math.Hypot(float64(cur.X-start.X), float64(cur.Y-start.Y)) > float64(s.cfg.MouseTakeoverPx) {
					s.stop(errStopMouse, time.Now())
					return
				}
			}
		}
	}()
	return func() { close(done) }
}

// noteRest remembers where the mouse is after the agent acted.
func (s *Server) noteRest(ctx context.Context) {
	at, err := s.drv.CursorPosition(ctx)
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	s.sess.rest = nil
	if err == nil && s.drv.Capabilities().MouseTakeover {
		s.sess.rest = &at
	}
}

// watchBetweenCalls lets the user take over by moving the mouse while the
// agent decides what to do next, for as long as it is shown as in control.
func (s *Server) watchBetweenCalls(ctx context.Context) {
	if s.paused(time.Now()) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, stopReach)
	s.sess.mu.Lock()
	rest := s.sess.rest
	if rest == nil {
		s.sess.mu.Unlock()
		cancel()
		return
	}
	s.sess.unwatch = cancel
	s.sess.mu.Unlock()
	go func() {
		defer cancel()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			cur, err := s.drv.CursorPosition(ctx)
			if err != nil || math.Hypot(float64(cur.X-rest.X), float64(cur.Y-rest.Y)) <= float64(s.cfg.MouseTakeoverPx) {
				continue
			}
			// The next call may have begun meanwhile; it moves the mouse itself.
			if ctx.Err() == nil && s.stop(errStopMouse, time.Now()) {
				s.showStopped()
			}
			return
		}
	}()
}

// movesMouse reports whether a command moves the pointer by itself.
func movesMouse(k dsl.Kind) bool {
	switch k {
	case dsl.CmdClick, dsl.CmdDoubleClick, dsl.CmdRightClick, dsl.CmdClickElement, dsl.CmdMove, dsl.CmdDrag, dsl.CmdScroll:
		return true
	}
	return false
}

// show updates the presence layer, on drivers that have one.
func (s *Server) show(v driver.PresenceView) {
	if p, ok := s.drv.(driver.Presenter); ok && s.cfg.Presence {
		v.Agent = s.agentName()
		p.SetPresence(v)
	}
}

// showStep tells the user which command runs now, or would run in a dry run,
// and outlines the control it is about to use.
func (s *Server) showStep(cmd dsl.Command, elems []driver.Element, dctx driver.DesktopContext, preview bool) {
	label := func(id int) (string, bool) {
		for _, el := range elems {
			if el.ID == id && !el.Redacted {
				return el.Label, true
			}
		}
		return "", false
	}
	v := driver.PresenceView{State: s.presenceState(), Active: true, Caption: companion.Describe(cmd, label, preview)}
	for _, el := range elems {
		if cmd.Kind == dsl.CmdClickElement && el.ID == cmd.ElementID {
			v.Target = elementRect(el, dctx)
		}
	}
	s.show(v)
}

func (s *Server) presenceState() driver.PresenceState {
	if s.engine != nil && s.engine.Mode() == modes.DryRun {
		return driver.PresenceDryRun
	}
	return driver.PresenceWorking
}

// elementRect converts a control's 0 to 1000 box to screen pixels.
func elementRect(el driver.Element, dctx driver.DesktopContext) image.Rectangle {
	if el.Width <= 0 || el.Height <= 0 || dctx.ScreenWidth <= 0 || dctx.ScreenHeight <= 0 {
		return image.Rectangle{}
	}
	x1, y1 := screen.MapNormalized(el.X-el.Width/2, el.Y-el.Height/2, dctx.ScreenWidth, dctx.ScreenHeight)
	x2, y2 := screen.MapNormalized(el.X+el.Width/2, el.Y+el.Height/2, dctx.ScreenWidth, dctx.ScreenHeight)
	return image.Rect(x1, y1, x2, y2)
}

// previewGlide shows in a dry run where the click would land.
func (s *Server) previewGlide(ctx context.Context, cmd dsl.Command, elems []driver.Element, dctx driver.DesktopContext) {
	p, ok := s.drv.(driver.Presenter)
	if !ok || !s.cfg.Presence || !movesMouse(cmd.Kind) || cmd.Relative {
		return
	}
	x, y := cmd.X, cmd.Y
	if cmd.Kind == dsl.CmdClickElement {
		found := false
		for _, el := range elems {
			if el.ID == cmd.ElementID {
				x, y, found = el.X, el.Y, true
			}
		}
		if !found {
			return
		}
	}
	px, py := screen.MapNormalized(x, y, dctx.ScreenWidth, dctx.ScreenHeight)
	_ = p.GlideTo(ctx, px, py)
}

func (s *Server) agentName() string {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	if s.sess.agent == "" {
		return "An agent"
	}
	return s.sess.agent
}

// setAgent keeps the name the client gives in initialize. The client chooses
// it, so it is only shown and never used to decide anything.
func (s *Server) setAgent(name, title string) {
	if strings.TrimSpace(title) != "" {
		name = title
	}
	s.sess.mu.Lock()
	s.sess.agent = displayName(name)
	s.sess.mu.Unlock()
}

// knownClients gives the usual product name for names meant for programs.
var knownClients = []struct{ part, name string }{
	{"claude-code", "Claude Code"},
	{"claude-ai", "Claude"},
	{"cursor", "Cursor"},
	{"codex", "Codex"},
	{"gemini", "Gemini CLI"},
	{"windsurf", "Windsurf"},
	{"visual studio code", "VS Code"},
	{"vscode", "VS Code"},
	{"antigravity", "Antigravity"},
}

// displayName turns a client's name into a short, plain one.
func displayName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	lower := strings.ToLower(name)
	for _, k := range knownClients {
		if lower == k.part || strings.HasPrefix(lower, k.part+"-") || strings.HasPrefix(lower, k.part+" ") {
			return k.name
		}
	}
	if r := []rune(name); len(r) > maxAgentName {
		name = strings.TrimSpace(string(r[:maxAgentName-1])) + "…"
	}
	return name
}
