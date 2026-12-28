package provider

import (
	"context"
	"strings"
	"sync"
	"time"
)

// MockBrain is an intelligent offline/demo Brain that understands natural-language
// tasks (charts, dark mode, pointing, emailing, mid-flight steering, terminal
// commands) and streams DSL lines at human-watchable speed with zero API keys.
// It also accepts scripted turns for deterministic Go tests.
type MockBrain struct {
	mu       sync.Mutex
	scripted [][]string
	turnIdx  int
	delay    time.Duration
}

// NewMockBrain creates an interactive offline MockBrain.
func NewMockBrain() *MockBrain {
	return &MockBrain{delay: 90 * time.Millisecond}
}

// NewScriptedMockBrain creates a deterministic Brain replaying fixed DSL turns.
func NewScriptedMockBrain(turns [][]string) *MockBrain {
	return &MockBrain{scripted: turns}
}

// Name returns "mock".
func (m *MockBrain) Name() string { return "mock" }

// StreamTurn streams either scripted test turns or reactive demo DSL plans.
func (m *MockBrain) StreamTurn(ctx context.Context, in TurnInput) (<-chan StreamChunk, error) {
	ch := make(chan StreamChunk, 16)
	go func() {
		defer close(ch)
		lines := m.planLines(in)
		for _, line := range lines {
			if ctx.Err() != nil {
				return
			}
			if m.delay > 0 {
				select {
				case <-time.After(m.delay):
				case <-ctx.Done():
					return
				}
			}
			select {
			case ch <- StreamChunk{Line: line}:
			case <-ctx.Done():
				return
			}
		}
		ch <- StreamChunk{Done: true}
	}()
	return ch, nil
}

func (m *MockBrain) planLines(in TurnInput) []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.scripted) > 0 {
		if m.turnIdx >= len(m.scripted) {
			if in.DoneClaim != "" {
				return []string{"done " + in.DoneClaim}
			}
			return []string{"done Script complete"}
		}
		out := m.scripted[m.turnIdx]
		m.turnIdx++
		return out
	}

	// The demo cannot see the screen, so it stands by its result.
	if in.DoneClaim != "" && in.SteeringNote == "" {
		return []string{"done " + in.DoneClaim}
	}

	goal := strings.ToLower(in.Goal)
	steer := strings.ToLower(in.SteeringNote)

	// Mid-flight steering overrides only the pending step!
	if steer != "" {
		if strings.Contains(steer, "right") {
			return []string{
				"say Redirecting: moving legend to the right instead",
				"circle 258,812,48 #10b981 id steer",
				"click_element 2",
				"done Updated legend position to right after mid-flight redirection",
			}
		}
		if strings.Contains(steer, "dark") {
			return []string{
				"say Redirecting: switching to Dark Mode",
				"click_element 4",
				"done Dark Mode toggled per mid-flight steering",
			}
		}
	}

	// Interactive built-in scenarios for the Docker/Web demo
	switch {
	case strings.Contains(goal, "where") || strings.Contains(goal, "point") || strings.Contains(goal, "show"):
		return []string{
			"say Highlighting the Bar Chart and Dark Mode controls without clicking",
			"point 125,812 #38bdf8 : Bar Chart",
			"rect 640,180 795,250 #a855f7 : Dark Mode",
			"done Pointed to requested controls on screen",
		}
	case strings.Contains(goal, "bar") && strings.Contains(goal, "below"):
		return []string{
			"say Switching chart to bars, then moving legend below",
			"circle 125,812,45 #38bdf8 id step1",
			"click_element 1",
			"wait 450",
			"circle 398,812,45 #6366f1 id step2",
			"click_element 3",
			"done Switched to bar chart with legend below",
		}
	case strings.Contains(goal, "bar") && strings.Contains(goal, "right"):
		return []string{
			"say Switching chart to bars and placing legend on the right",
			"click_element 1",
			"wait 200",
			"click_element 2",
			"done Switched to bar chart with legend on the right",
		}
	case strings.Contains(goal, "dark"):
		return []string{
			"say Toggling Dark Mode on the desktop",
			"arrow 620,215 700,215 #38bdf8",
			"click_element 4",
			"done Dark Mode toggled",
		}
	case strings.Contains(goal, "send") || strings.Contains(goal, "email") || strings.Contains(goal, "mail"):
		return []string{
			"say Drafting message and requesting safety approval before sending",
			"click_element 5",
			"type Updated: deploying Actilo v1.0 tonight!",
			"click_element 6",
			"done Email approved and sent",
		}
	case strings.Contains(goal, "xcalc") || strings.Contains(goal, "calculator"):
		return []string{
			"say Launching X11 calculator inside the desktop sandbox",
			"open xcalc",
			"wait 500",
			"done Launched xcalc in X11 sandbox",
		}
	default:
		return []string{
			"say Inspecting active desktop and highlighting primary workspace",
			"rect 36,115 580,915 #38bdf8 : Active Workspace",
			"move 500,500 balanced",
			"done Task observed and completed in offline demo mode",
		}
	}
}
