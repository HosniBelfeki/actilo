package driver

import (
	"context"
	"errors"
	"image"
	"math"
	"time"
)

// Presence is what the person at the computer sees while an agent controls it:
// waves of light around the window it works in, a cursor of the agent's own that glides to each
// target, and a badge that names the agent and says how to stop it. It is
// drawn above every app, lets clicks through, and is left out of the
// screenshots the agent sees.

// ErrUserTookOver is returned when the person moves the mouse while the
// agent's cursor is on its way to a target. The click is then not made.
var ErrUserTookOver = errors.New("the user moved the mouse and took control")

// PresenceState picks the color and the wording of the presence layer.
type PresenceState string

const (
	PresenceWorking PresenceState = "working"
	PresenceBlocked PresenceState = "blocked" // a safety check refused a step
	PresenceDryRun  PresenceState = "dry_run"
	PresenceStopped PresenceState = "stopped"
	PresenceWaiting PresenceState = "waiting" // the person uses the agent's window, so it waits
)

// PresenceView is one update of the presence layer.
type PresenceView struct {
	Agent   string // name shown to the user, for example "Claude Code"
	State   PresenceState
	Caption string // what the agent is doing now, in a few words
	// Active is true while a request is running. The layer hides by itself a
	// few seconds after the last active update, so it can never stay behind.
	Active bool
	// Target is the control about to be used, in screen pixels.
	// An empty rectangle draws no outline.
	Target image.Rectangle
}

// Presenter is implemented by drivers that can draw the presence layer.
type Presenter interface {
	// StartPresence turns the layer on. During a glide, a mouse movement of
	// more than takeoverPx pixels means the user takes over.
	StartPresence(ctx context.Context, takeoverPx int)
	SetPresence(v PresenceView)
	// GlideTo moves the agent's cursor to a point without moving the mouse.
	GlideTo(ctx context.Context, px, py int) error
}

const (
	// presenceLinger keeps the layer up between two requests, while the agent
	// decides what to do next, so it does not blink on every step.
	presenceLinger = 12 * time.Second
	presenceFade   = 220 * time.Millisecond

	splashTime = 720 * time.Millisecond
)

// glideDuration is short enough not to slow the agent down much, and long
// enough for the eye to follow the cursor to its target.
func glideDuration(dist float64) time.Duration {
	if dist < 2 {
		return 0
	}
	ms := math.Min(140+dist*0.16, 360)
	return time.Duration(ms * float64(time.Millisecond))
}

// glide is one movement of the agent's cursor along a slight arc.
type glide struct {
	fromX, fromY, toX, toY float64
	start                  time.Time
	dur                    time.Duration
}

func newGlide(fromX, fromY, toX, toY float64, now time.Time, reduced bool) glide {
	g := glide{fromX: fromX, fromY: fromY, toX: toX, toY: toY, start: now}
	if !reduced {
		g.dur = glideDuration(math.Hypot(toX-fromX, toY-fromY))
	}
	return g
}

func (g glide) done(now time.Time) bool { return now.Sub(g.start) >= g.dur }

// at returns the position at a moment. It starts and ends exactly on its two
// points, and slows down before the target.
func (g glide) at(now time.Time) (x, y float64) {
	if g.done(now) {
		return g.toX, g.toY
	}
	t := math.Max(0, float64(now.Sub(g.start))/float64(g.dur))
	t = t * t * t * (t*(t*6-15) + 10)
	dx, dy := g.toX-g.fromX, g.toY-g.fromY
	// The arc bends by 8% of the distance, at most 60 pixels.
	bend := math.Min(0.08, 60/math.Max(1, math.Hypot(dx, dy)))
	arc := 4 * t * (1 - t) * bend
	return g.fromX + dx*t + dy*arc, g.fromY + dy*t - dx*arc
}

// presenceAlpha is the opacity of the whole layer: it fades in, stays while a
// request is active and for presenceLinger after it, then fades out.
func presenceAlpha(now, shownAt, idleSince time.Time, active bool) float64 {
	if shownAt.IsZero() {
		return 0
	}
	in := clamp01(float64(now.Sub(shownAt)) / float64(presenceFade))
	if active {
		return in
	}
	out := 1 - clamp01(float64(now.Sub(idleSince)-presenceLinger)/float64(presenceFade))
	return math.Min(in, out)
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// title is the first line of the badge.
func (v PresenceView) title() string {
	name := v.Agent
	if name == "" {
		name = "An agent"
	}
	switch v.State {
	case PresenceDryRun:
		return name + " is previewing, nothing is clicked"
	case PresenceStopped:
		return "You have control"
	case PresenceWaiting:
		return "Your turn. " + name + " goes on when you stop"
	case PresenceBlocked:
		return "Actilo blocked a step from " + name
	default:
		return name + " is using your computer"
	}
}

// cornerBadge puts the badge out of the way, at the bottom right.
func cornerBadge(area image.Rectangle, w, h int) image.Point {
	return image.Pt(max(area.Min.X, area.Max.X-w), max(area.Min.Y, area.Max.Y-h))
}

// placeBadge puts a badge of w by h pixels at the bottom of the window, inside
// it when it is large, and below it when it is small and would lose controls.
func placeBadge(win, area image.Rectangle, w, h int, scale float64) image.Point {
	px := func(v float64) int { return int(math.Round(v * scale)) }
	y := win.Max.Y - h - px(14)
	if win.Dx() < px(800) && win.Max.Y+h <= area.Max.Y+px(badgeShadow) {
		y = win.Max.Y - px(4)
	}
	x := (win.Min.X+win.Max.X)/2 - w/2
	return image.Pt(
		max(area.Min.X, min(x, area.Max.X-w)),
		max(area.Min.Y, min(y, area.Max.Y-h)),
	)
}
