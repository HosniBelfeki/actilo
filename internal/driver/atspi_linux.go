//go:build linux

package driver

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	atspiAccessible = "org.a11y.atspi.Accessible"
	atspiRoot       = dbus.ObjectPath("/org/a11y/atspi/accessible/root")

	// Limits for one read. A cut list is reported as partial, never as whole.
	atspiMaxControls = 400
	atspiMaxNodes    = 6000
	atspiMaxDepth    = 40
	atspiMaxKids     = 1500
	atspiMaxText     = 200
	atspiBudget      = 2500 * time.Millisecond
	atspiWorkers     = 24

	stateActive  = 1
	stateShowing = 25
)

// atspiReader reads the controls of the window in front. The connection stays
// open between reads.
type atspiReader struct {
	mu   sync.Mutex
	conn *dbus.Conn
}

type atspiRef struct {
	Name string
	Path dbus.ObjectPath
}

// bus connects to the accessibility bus, which has its own address.
func (a *atspiReader) bus(ctx context.Context) (*dbus.Conn, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conn != nil && a.conn.Connected() {
		return a.conn, nil
	}
	session, err := sessionBus()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	status := session.Object("org.a11y.Bus", "/org/a11y/bus")
	var addr string
	if err := status.CallWithContext(ctx, "org.a11y.Bus.GetAddress", 0).Store(&addr); err != nil {
		return nil, err
	}
	// Apps publish their controls only while this is on. It is the switch every
	// accessibility tool turns on, and it does not start a screen reader.
	var on dbus.Variant
	err = status.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.a11y.Status", "IsEnabled").Store(&on)
	if v, ok := on.Value().(bool); err == nil && ok && !v {
		_ = status.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", 0, "org.a11y.Status", "IsEnabled", dbus.MakeVariant(true)).Err
	}
	conn, err := dbus.Connect(addr)
	if err != nil {
		return nil, err
	}
	a.conn = conn
	return conn, nil
}

// read returns the controls of the window in front. ErrControlsUnread means
// that no app says it has the window in front, or that it did not answer.
func (a *atspiReader) read(ctx context.Context) ([]atspiNode, error) {
	win, err := a.readWindow(ctx)
	return win.Nodes, err
}

func (a *atspiReader) walk(ctx context.Context) (*atspiWalk, error) {
	conn, err := a.bus(ctx)
	if err != nil {
		return nil, err
	}
	return &atspiWalk{ctx: ctx, conn: conn, slots: make(chan struct{}, atspiWorkers)}, nil
}

// title returns the name of the window in front, or "".
func (a *atspiReader) title(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, atspiBudget)
	defer cancel()
	w, err := a.walk(ctx)
	if err != nil {
		return ""
	}
	if win, _, ok := w.activeWindow(); ok {
		return w.name(win)
	}
	return ""
}

func (a *atspiReader) readWindow(ctx context.Context) (atspiWindow, error) {
	var out atspiWindow
	ctx, cancel := context.WithTimeout(ctx, atspiBudget)
	defer cancel()
	w, err := a.walk(ctx)
	if err != nil {
		return out, ErrControlsUnread
	}
	win, shell, ok := w.activeWindow()
	if !ok {
		return out, ErrControlsUnread
	}
	w.partial = shell // an app without accessibility may be behind it
	out.Title = w.name(win)
	if box, err := w.extents(win); err == nil {
		out.Box = box
	}
	w.wg.Add(1)
	w.visit(win, 0)
	w.wg.Wait()
	// Order must not depend on which answer came first.
	sortAtspi(w.nodes)
	out.Nodes = w.nodes
	if len(w.nodes) == 0 {
		return out, ErrControlsUnread // it may draw its controls by itself
	}
	if w.partial || ctx.Err() != nil {
		return out, ErrControlsPartial
	}
	return out, nil
}

// press clicks a control through its app, after checking that it is still the
// one from the list. A text field gets the keyboard instead.
func (a *atspiReader) press(ctx context.Context, el Element) error {
	gone := fmt.Errorf("control %d (%s %q) changed since it was read; nothing was clicked", el.ID, el.Role, el.Label)
	i := strings.Index(el.ref, "/")
	if i <= 0 {
		return gone
	}
	r := atspiRef{Name: el.ref[:i], Path: dbus.ObjectPath(el.ref[i:])}
	ctx, cancel := context.WithTimeout(ctx, atspiBudget)
	defer cancel()
	w, err := a.walk(ctx)
	if err != nil {
		return err
	}
	var role string
	if err := w.call(r, atspiAccessible+".GetRoleName").Store(&role); err != nil || role != el.Role ||
		strings.TrimSpace(w.name(r)) != el.Label || !has(w.states(r), stateShowing) {
		return gone
	}
	var ok bool
	if atspiTakesText(role) {
		if err := w.call(r, "org.a11y.atspi.Component.GrabFocus").Store(&ok); err != nil || !ok {
			return fmt.Errorf("%s %q did not take the keyboard", el.Role, el.Label)
		}
		return nil
	}
	var actions []struct{ Name, Description, Keys string }
	_ = w.call(r, "org.a11y.atspi.Action.GetActions").Store(&actions)
	names := make([]string, len(actions))
	for i, act := range actions {
		names[i] = act.Name
	}
	n := atspiAction(names)
	if n < 0 {
		return fmt.Errorf("%s %q cannot be clicked by id; use its position in the screenshot", el.Role, el.Label)
	}
	if err := w.call(r, "org.a11y.atspi.Action.DoAction", int32(n)).Store(&ok); err != nil || !ok {
		return fmt.Errorf("%s %q did not react to the click", el.Role, el.Label)
	}
	return nil
}

type atspiWalk struct {
	ctx   context.Context
	conn  *dbus.Conn
	slots chan struct{}
	wg    sync.WaitGroup

	mu      sync.Mutex
	nodes   []atspiNode
	seen    int
	partial bool
}

func (w *atspiWalk) call(r atspiRef, method string, args ...any) *dbus.Call {
	select {
	case w.slots <- struct{}{}:
	case <-w.ctx.Done():
		return &dbus.Call{Err: w.ctx.Err()}
	}
	defer func() { <-w.slots }()
	return w.conn.Object(r.Name, r.Path).CallWithContext(w.ctx, method, 0, args...)
}

func (w *atspiWalk) children(r atspiRef) ([]atspiRef, error) {
	var out []atspiRef
	err := w.call(r, atspiAccessible+".GetChildren").Store(&out)
	return out, err
}

func (w *atspiWalk) name(r atspiRef) string {
	var v dbus.Variant
	if w.call(r, "org.freedesktop.DBus.Properties.Get", atspiAccessible, "Name").Store(&v) != nil {
		return ""
	}
	s, _ := v.Value().(string)
	return s
}

func (w *atspiWalk) extents(r atspiRef) ([4]int, error) {
	var b struct{ X, Y, W, H int32 }
	err := w.call(r, "org.a11y.atspi.Component.GetExtents", uint32(0)).Store(&b)
	return [4]int{int(b.X), int(b.Y), int(b.W), int(b.H)}, err
}

func (w *atspiWalk) states(r atspiRef) uint64 {
	var s []uint32
	if w.call(r, atspiAccessible+".GetState").Store(&s) != nil || len(s) < 2 {
		return 0
	}
	return uint64(s[0]) | uint64(s[1])<<32
}

func has(states uint64, bit uint) bool { return states&(1<<bit) != 0 }

// activeWindow finds the window that has the keyboard, over all apps. An app
// that hangs must not hold up the others, so each is asked on its own.
//
// The panel and the overview of GNOME are a window too, which can say that it
// is active. It only counts, with shell true, when no app says so.
func (w *atspiWalk) activeWindow() (win atspiRef, shell, ok bool) {
	apps, err := w.children(atspiRef{"org.a11y.atspi.Registry", atspiRoot})
	if err != nil {
		return atspiRef{}, false, false
	}
	type claim struct {
		win   atspiRef
		shell bool
	}
	claims := make(chan claim, len(apps)*4+1)
	var wg sync.WaitGroup
	for _, app := range apps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wins, _ := w.children(app)
			for _, win := range wins {
				if s := w.states(win); has(s, stateActive) && has(s, stateShowing) {
					select {
					case claims <- claim{win, w.name(app) == "gnome-shell"}:
					default:
					}
				}
			}
		}()
	}
	go func() { wg.Wait(); close(claims) }()

	var late <-chan time.Time // how long to wait for others after the first
	for {
		select {
		case c, more := <-claims:
			switch {
			case !more:
				return win, shell, ok
			case !ok || shell && !c.shell:
				win, shell, ok = c.win, c.shell, true
				late = time.After(60 * time.Millisecond)
				if shell {
					late = time.After(300 * time.Millisecond)
				}
			case !c.shell && c.win != win:
				// Two apps that both claim the front would make the list a guess.
				return atspiRef{}, false, false
			}
		case <-late:
			return win, shell, ok
		case <-w.ctx.Done():
			return win, shell, ok
		}
	}
}

// visit reads one node and then its children, side by side. Parts that are not
// showing (other tabs, scrolled away) are skipped with everything in them.
func (w *atspiWalk) visit(r atspiRef, depth int) {
	defer w.wg.Done()
	w.mu.Lock()
	w.seen++
	stop := w.seen > atspiMaxNodes || len(w.nodes) >= atspiMaxControls || depth > atspiMaxDepth
	w.partial = w.partial || stop
	w.mu.Unlock()
	if stop {
		return
	}
	var role string
	if err := w.call(r, atspiAccessible+".GetRoleName").Store(&role); err != nil {
		w.cut()
		return
	}
	if atspiControls[role] {
		if n, ok := w.control(r, role); ok {
			w.mu.Lock()
			if len(w.nodes) < atspiMaxControls {
				w.nodes = append(w.nodes, n)
			} else {
				w.partial = true
			}
			w.mu.Unlock()
		}
	}
	kids, err := w.children(r)
	if err != nil {
		w.cut()
		return
	}
	// Browsers and apps built on them show an empty page until accessibility is
	// on for them. The page has controls, but they are not in the tree.
	if len(kids) == 0 && strings.HasPrefix(role, "document") {
		w.cut()
	}
	if len(kids) > atspiMaxKids {
		kids = kids[:atspiMaxKids]
		w.cut()
	}
	for _, kid := range kids {
		w.wg.Add(1)
		go func() {
			if !has(w.states(kid), stateShowing) {
				if w.ctx.Err() != nil {
					w.cut()
				}
				w.wg.Done()
				return
			}
			w.visit(kid, depth+1)
		}()
	}
}

func (w *atspiWalk) cut() {
	w.mu.Lock()
	w.partial = true
	w.mu.Unlock()
}

func (w *atspiWalk) control(r atspiRef, role string) (atspiNode, bool) {
	box, err := w.extents(r)
	if err != nil {
		w.cut() // it is there, but nobody knows where
		return atspiNode{}, false
	}
	n := atspiNode{Role: role, Name: w.name(r), X: box[0], Y: box[1], W: box[2], H: box[3], Ref: r.Name + string(r.Path)}
	if role == "entry" || role == "text" {
		_ = w.call(r, "org.a11y.atspi.Text.GetText", int32(0), int32(atspiMaxText)).Store(&n.Value)
	}
	return n, true
}
