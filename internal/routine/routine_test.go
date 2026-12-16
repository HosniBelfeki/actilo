package routine

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/HosniBelfeki/actilo/internal/trace"
)

func TestStoreRoundTrip(t *testing.T) {
	s := NewStore(t.TempDir())
	r := Routine{Name: "morning-report", Steps: []string{"press ctrl+t", "url https://example.com", "scroll down 3"}}
	if err := s.Save(r); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := s.Get("morning-report")
	if err != nil || len(got.Steps) != 3 {
		t.Fatalf("Get: %+v %v", got, err)
	}
	list, _ := s.List()
	if len(list) != 1 {
		t.Fatalf("List len = %d", len(list))
	}
	if err := s.Delete("morning-report"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("morning-report"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestValidateRejectsBadInput(t *testing.T) {
	bad := []Routine{
		{Name: "../escape", Steps: []string{"press ctrl+t"}},
		{Name: "ok", Steps: nil},
		{Name: "ok", Steps: []string{"teleport 1,2"}},
		{Name: "ok", Steps: []string{"type sk-proj-aaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
	}
	for _, r := range bad {
		if r.Validate() == nil {
			t.Fatalf("expected validation error for %+v", r)
		}
	}
}

func TestFromTrace(t *testing.T) {
	dir := t.TempDir()
	rec, err := trace.NewRecorder(dir, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	rec.Record(trace.Event{Type: "run_start", Detail: "open the dashboard"})
	rec.Record(trace.Event{Type: "action_ok", Command: "say Opening"})
	rec.Record(trace.Event{Type: "action_ok", Command: "url https://example.com/dash"})
	rec.Record(trace.Event{Type: "action_err", Command: "click 10,10"})
	rec.Record(trace.Event{Type: "action_ok", Command: "click 500,500"})
	_ = rec.Close()

	r, err := FromTrace("dash", filepath.Join(dir, "run-1.jsonl"))
	if err != nil {
		t.Fatalf("FromTrace: %v", err)
	}
	if r.Description != "open the dashboard" || len(r.Steps) != 2 || r.Steps[0] != "url https://example.com/dash" {
		t.Fatalf("unexpected routine %+v", r)
	}
}
