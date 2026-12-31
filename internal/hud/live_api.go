package hud

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/live"
	"github.com/HosniBelfeki/actilo/internal/screen"
)

// liveStatus tells the UI whether a live conversation can start.
func (s *Server) liveStatus() map[string]any {
	set := s.liveSettings()
	ok, why := set.Available()
	return map[string]any{"available": ok, "reason": why, "model": set.Model}
}

func (s *Server) liveSettings() live.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.liveSet
}

// handleLive is one live conversation over a WebSocket. Binary messages are
// 16-bit mono PCM: the microphone at 16 kHz in, the voice at 24 kHz out. Text
// messages are events for the UI. Closing the socket ends the conversation.
// The key of the voice service never reaches the page.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(64 << 10)
	c := &liveClient{conn: conn}

	s.mu.Lock()
	busy := s.live
	s.live = true
	s.mu.Unlock()
	if busy {
		c.Event(live.EventEnded, "A live conversation is already open.")
		return
	}
	defer func() {
		s.mu.Lock()
		s.live = false
		s.mu.Unlock()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &liveHost{s: s}
	session := live.New(s.liveSettings(), h, c)
	h.tell = session.Tell

	go func() {
		defer cancel()
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.BinaryMessage && len(data) > 0 {
				session.Hear(data)
			}
		}
	}()
	events, unsub := s.engine.Subscribe()
	defer unsub()
	go h.follow(ctx, events)

	reason := ""
	if err := session.Run(ctx); err != nil {
		reason = err.Error()
	}
	c.Event(live.EventEnded, reason)
}

type liveClient struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (c *liveClient) Audio(pcm []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = c.conn.WriteMessage(websocket.BinaryMessage, pcm)
}

func (c *liveClient) Event(kind, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = c.conn.WriteJSON(map[string]string{"type": kind, "text": text})
}

// liveHost lets the conversation use the engine. It has no way to approve a
// step: that stays a click in the pill or the dashboard.
type liveHost struct {
	s    *Server
	tell func(string)

	mu    sync.Mutex
	doing string
}

func (h *liveHost) RunTask(task string) string {
	if h.s.startOrSteer(task, h.finished) {
		return "Started. It is not done yet: an ACTILO_EVENT will say how it ended."
	}
	return "A task was already running, so it was changed to include this."
}

func (h *liveHost) ChangeTask(note string) string {
	if !h.TaskRunning() {
		return "No task is running. Use run_task to start one."
	}
	h.s.engine.Steer(note)
	return "The running task was told."
}

func (h *liveHost) StopTask() string {
	if !h.TaskRunning() {
		return "No task is running."
	}
	h.s.engine.Stop("You asked to stop.")
	return "Stopped."
}

func (h *liveHost) TaskStatus() string {
	if !h.TaskRunning() {
		return "No task is running."
	}
	if q := h.s.engine.Question(); q != "" {
		return fmt.Sprintf("Waiting for the person to answer: %q", q)
	}
	if h.s.engine.State() == agent.StateAwaitingReview {
		return "Waiting for the person to click Allow or Deny."
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.doing == "" {
		return "Working on it."
	}
	return "Now: " + h.doing
}

func (h *liveHost) TaskRunning() bool {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	return h.s.runBusy
}

// Screen is a picture for reading, so it is larger than the ones the engine
// clicks on, and smaller again when it would be too heavy to send.
func (h *liveHost) Screen(ctx context.Context) ([]byte, error) {
	img, err := h.s.drv.Capture(ctx)
	if err != nil {
		return nil, err
	}
	var frame screen.Frame
	for _, p := range []screen.Processor{screen.NewProcessor(1280, 60, false), screen.NewProcessor(1024, 45, false)} {
		if frame, err = p.Process(img); err != nil || len(frame.JPEG) <= live.MaxFrameBytes {
			break
		}
	}
	return frame.JPEG, err
}

func (h *liveHost) finished(res agent.RunResult, err error) {
	summary := strings.TrimSpace(res.Summary)
	switch {
	case res.State == agent.StateCompleted:
		h.tell(fmt.Sprintf("The task ended. Result: %q", summary))
	case res.State == agent.StateStopped:
		h.tell(fmt.Sprintf("The task was stopped before it was finished: %q", summary))
	default:
		if summary == "" && err != nil {
			summary = err.Error()
		}
		h.tell(fmt.Sprintf("The task failed: %q", summary))
	}
}

// follow keeps what the task is doing now, and passes on approval requests.
func (h *liveHost) follow(ctx context.Context, events <-chan agent.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			switch ev.Type {
			case "companion":
				h.mu.Lock()
				h.doing = ev.Message
				h.mu.Unlock()
			case "question":
				note := fmt.Sprintf("The task asks the person: %q.", ev.Message)
				if options, _ := ev.Meta["options"].([]string); len(options) > 0 {
					note += fmt.Sprintf(" Possible answers: %q.", options)
				}
				h.tell(note + " Ask them, and pass on their own words with change_task. Never answer for them.")
			case "confirm_request":
				h.tell(fmt.Sprintf("The task needs approval before this step: %q. The person must click Allow or Deny.", ev.Message))
			}
		}
	}
}
