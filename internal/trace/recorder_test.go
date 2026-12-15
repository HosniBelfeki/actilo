package trace

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRecorderAndSummarize(t *testing.T) {
	dir := t.TempDir()
	rec, err := NewRecorder(dir, "run-test")
	if err != nil {
		t.Fatalf("NewRecorder() error = %v", err)
	}
	t0 := time.Now().UTC()
	rec.Record(Event{Timestamp: t0, Turn: 1, Type: "action_ok", Command: "click_element 1", LatencyMs: 8})
	rec.Record(Event{Timestamp: t0.Add(150 * time.Millisecond), Turn: 1, Type: "confirm_requested", Command: "click_element 6"})
	rec.Record(Event{Timestamp: t0.Add(250 * time.Millisecond), Turn: 2, Type: "mid_flight_steer", Detail: "right"})
	if err := rec.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	events, sum, err := LoadFile(filepath.Join(dir, "run-test.jsonl"))
	if err != nil {
		t.Fatalf("LoadFile() error = %v", err)
	}
	if len(events) != 3 || sum.ActionsRun != 1 || sum.ConfirmGates != 1 || sum.SteeredCount != 1 || sum.TotalTurns != 2 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
}
