// Package routine stores named, replayable sequences of DSL steps.
//
// A routine is usually captured from a successful run's trace. Replay never
// bypasses anything: each step goes through the active mode and the safety
// gate again, and every confirmation is asked again.
package routine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/redact"
	"github.com/HosniBelfeki/actilo/internal/trace"
)

// MaxSteps is the largest number of steps a routine may hold.
const MaxSteps = 60

// Routine is a named list of DSL steps.
type Routine struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Steps       []string  `json:"steps"`
	Source      string    `json:"source,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_\-]{0,63}$`)

// ErrNotFound is returned when a routine does not exist.
var ErrNotFound = errors.New("routine not found")

// Validate checks the name and that every step parses and holds no secret.
func (r Routine) Validate() error {
	if !nameRe.MatchString(r.Name) {
		return fmt.Errorf("routine name %q must be 1-64 lower-case letters, digits, - or _", r.Name)
	}
	if len(r.Steps) == 0 {
		return errors.New("routine has no steps")
	}
	if len(r.Steps) > MaxSteps {
		return fmt.Errorf("routine has %d steps (max %d)", len(r.Steps), MaxSteps)
	}
	for i, s := range r.Steps {
		if strings.Contains(s, redact.Placeholder) || redact.Contains(s) {
			return fmt.Errorf("step %d holds a secret or redacted value; routines never store secrets", i+1)
		}
		if _, err := dsl.ParseLine(s); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}

// Commands parses the steps.
func (r Routine) Commands() ([]dsl.Command, error) {
	out := make([]dsl.Command, 0, len(r.Steps))
	for i, s := range r.Steps {
		c, err := dsl.ParseLine(s)
		if err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
		out = append(out, c)
	}
	return out, nil
}

// FromTrace builds a routine from the executed actions of a JSONL trace.
// Captions, done markers and annotation clears are left out.
func FromTrace(name, path string) (Routine, error) {
	events, _, err := trace.LoadFile(path)
	if err != nil {
		return Routine{}, err
	}
	r := Routine{Name: name, Source: filepath.Base(path), CreatedAt: time.Now().UTC()}
	for _, ev := range events {
		switch ev.Type {
		case "run_start":
			if r.Description == "" {
				r.Description = ev.Detail
			}
		case "action_ok":
			c, err := dsl.ParseLine(ev.Command)
			if err != nil {
				continue
			}
			switch c.Kind {
			case dsl.CmdSay, dsl.CmdDone, dsl.CmdClear, dsl.CmdConfirm, dsl.CmdZoom, dsl.CmdAsk:
				continue
			}
			r.Steps = append(r.Steps, c.Raw)
		}
	}
	return r, r.Validate()
}

// Store keeps routines as JSON files in a folder.
type Store struct{ Dir string }

// NewStore returns a store rooted at dir.
func NewStore(dir string) Store { return Store{Dir: dir} }

func (s Store) path(name string) string { return filepath.Join(s.Dir, name+".json") }

// Save writes r atomically, after validation.
func (s Store) Save(r Routine) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("create routines dir: %w", err)
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path(r.Name) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(r.Name))
}

// Get loads one routine.
func (s Store) Get(name string) (Routine, error) {
	if !nameRe.MatchString(name) {
		return Routine{}, ErrNotFound
	}
	data, err := os.ReadFile(s.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return Routine{}, ErrNotFound
	}
	if err != nil {
		return Routine{}, err
	}
	var r Routine
	if err := json.Unmarshal(data, &r); err != nil {
		return Routine{}, fmt.Errorf("parse routine %s: %w", name, err)
	}
	return r, r.Validate()
}

// List returns every valid routine, sorted by name.
func (s Store) List() ([]Routine, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Routine
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if r, err := s.Get(strings.TrimSuffix(e.Name(), ".json")); err == nil {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Delete removes a routine.
func (s Store) Delete(name string) error {
	if !nameRe.MatchString(name) {
		return ErrNotFound
	}
	err := os.Remove(s.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return err
}
