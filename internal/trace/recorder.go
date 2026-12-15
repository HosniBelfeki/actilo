// Package trace records and replays deterministic JSONL session traces for
// debugging, auditability, and OSWorld-style benchmarking.
package trace

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/HosniBelfeki/actilo/internal/redact"
)

// Event represents a single recorded step, action, safety gate, or state change.
type Event struct {
	Timestamp time.Time      `json:"ts"`
	RunID     string         `json:"run_id"`
	Turn      int            `json:"turn,omitempty"`
	Type      string         `json:"type"`
	Command   string         `json:"command,omitempty"`
	Detail    string         `json:"detail,omitempty"`
	LatencyMs int64          `json:"latency_ms,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// Summary aggregates metrics from a JSONL trace file.
type Summary struct {
	RunID        string `json:"run_id"`
	TotalEvents  int    `json:"total_events"`
	TotalTurns   int    `json:"total_turns"`
	ActionsRun   int    `json:"actions_run"`
	ConfirmGates int    `json:"confirm_gates"`
	BlockedCount int    `json:"blocked_count"`
	SteeredCount int    `json:"steered_count"`
	TotalDurMs   int64  `json:"total_duration_ms"`
}

// Recorder appends structured JSONL events to disk or memory.
type Recorder struct {
	mu     sync.Mutex
	runID  string
	file   *os.File
	events []Event
}

// NewRecorder creates a trace recorder. If dir is non-empty, writes <runID>.jsonl.
func NewRecorder(dir, runID string) (*Recorder, error) {
	r := &Recorder{runID: runID}
	if dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create trace dir: %w", err)
		}
		f, err := os.OpenFile(filepath.Join(dir, runID+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, fmt.Errorf("open trace file: %w", err)
		}
		r.file = f
	}
	return r, nil
}

// Record appends an event thread-safely.
func (r *Recorder) Record(ev Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if ev.RunID == "" {
		ev.RunID = r.runID
	}
	// Secrets never reach disk or the in-memory event list.
	ev.Command = redact.String(ev.Command)
	ev.Detail = redact.String(ev.Detail)
	ev.Meta = redact.Map(ev.Meta)
	r.events = append(r.events, ev)
	if r.file != nil {
		if line, err := json.Marshal(ev); err == nil {
			_, _ = r.file.Write(append(line, '\n'))
		}
	}
}

// Events returns a copy of all recorded events.
func (r *Recorder) Events() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Event, len(r.events))
	copy(out, r.events)
	return out
}

// Close flushes and closes the underlying trace file if open.
func (r *Recorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		err := r.file.Close()
		r.file = nil
		return err
	}
	return nil
}

// LoadFile reads a JSONL trace file and computes a Summary.
func LoadFile(path string) ([]Event, Summary, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, Summary{}, err
	}
	defer f.Close()

	var events []Event
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil {
			return nil, Summary{}, fmt.Errorf("parse trace line: %w", err)
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		return nil, Summary{}, err
	}
	return events, Summarize(events), nil
}

// Summarize computes benchmark and safety metrics over a trace slice.
func Summarize(events []Event) Summary {
	var s Summary
	if len(events) == 0 {
		return s
	}
	s.RunID = events[0].RunID
	s.TotalEvents = len(events)
	maxTurn := 0
	for _, ev := range events {
		if ev.Turn > maxTurn {
			maxTurn = ev.Turn
		}
		switch ev.Type {
		case "action_ok":
			s.ActionsRun++
		case "confirm_requested":
			s.ConfirmGates++
		case "safety_blocked":
			s.BlockedCount++
		case "mid_flight_steer":
			s.SteeredCount++
		}
	}
	s.TotalTurns = maxTurn
	s.TotalDurMs = events[len(events)-1].Timestamp.Sub(events[0].Timestamp).Milliseconds()
	return s
}
