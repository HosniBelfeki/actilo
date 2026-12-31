package driver

import (
	"context"
	"errors"
)

// Sharing lets a person and an agent use one computer at the same time. The
// agent gets a window of its own: it sees and controls only that one, also when
// the person works in another window in front of it. A press of a button goes
// through the app and needs neither the mouse nor the focus. For everything
// else the agent waits until the person pauses, takes the focus for a moment,
// and gives it back together with the mouse.
type Sharing interface {
	// ShareDesktop turns sharing on. Moving the mouse then no longer stops
	// the agent. Pressing Esc twice still does. browserDir is the folder for a
	// browser profile of the agent's own, "" to use the person's browser.
	ShareDesktop(browserDir string)
	// Batch runs several steps as one: the agent takes the focus once and gives
	// it back at the end, or as soon as the person needs it.
	Batch(fn func())
	// Windows lists the app windows, the one in front first.
	Windows(ctx context.Context) ([]Window, error)
	// UseWindow makes a window the agent's.
	UseWindow(ctx context.Context, id int64) error
	// OwnWindow returns the agent's window, false before it has one.
	OwnWindow(ctx context.Context) (Window, bool)
}

// Window is one app window.
type Window struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	App       string `json:"app,omitempty"`
	Front     bool   `json:"in_front,omitempty"`
	Own       bool   `json:"yours,omitempty"` // the agent works in it
	Minimized bool   `json:"minimized,omitempty"`
}

var (
	// ErrUserBusy means that the person kept typing or moving the mouse, so
	// there was no moment to take the focus.
	ErrUserBusy = errors.New("the user is typing or using the mouse right now, so this step was not done. Wait a few seconds and send it again")
	// ErrOutsideWindow means a position that is not in the agent's window.
	ErrOutsideWindow = errors.New("this position is outside your window, and the user is using the rest of the screen. Take a new snapshot, or pick another window with desktop_windows")
	// ErrCovered means that a window of the person lies over the spot, although
	// the agent's is in front: some windows always stay on top.
	ErrCovered = errors.New("a window that the user keeps on top covers this spot, so the click was not made. Use another control or the keyboard, or ask the user to move it")
	// ErrNoWindow means keys without a window to send them to. The window in
	// front is the person's.
	ErrNoWindow = errors.New("you have no window yet. Open an app or a url, click in a window, or pick one with desktop_windows, and then type")
	// ErrNotResponding means that the app of the agent's window is frozen.
	ErrNotResponding = errors.New("the app in your window does not respond. Wait a few seconds and try again, or tell the user that it is frozen. Work that was not saved there may be lost if it is closed")
	// ErrWindowGone means the agent's window was closed.
	ErrWindowGone = errors.New("your window was closed. Pick another one with desktop_windows, or open the app again")
)
