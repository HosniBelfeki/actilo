//go:build linux

package driver

import (
	"context"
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
	session, err := dbus.ConnectSessionBus()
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
	ctx, cancel := context.WithTimeout(ctx, atspiBudget)
	defer cancel()
	conn, err := a.bus(ctx)
	if err != nil {
		return nil, ErrControlsUnread
	}
	w := &atspiWalk{ctx: ctx, conn: conn, slots: make(chan struct{}, atspiWorkers)}
	win, ok := w.activeWindow()
	if !ok {
		return nil, ErrControlsUnread
	}
	w.wg.Add(1)
	w.visit(win, 0)
	w.wg.Wait()
	// Order must not depend on which answer came first.
	sortAtspi(w.nodes)
	if len(w.nodes) == 0 {
		return nil, ErrControlsUnread // it may draw its controls by itself
	}
	if w.partial || ctx.Err() != nil {
		return w.nodes, ErrControlsPartial
	}
	return w.nodes, nil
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
func (w *atspiWalk) activeWindow() (atspiRef, bool) {
	apps, err := w.children(atspiRef{"org.a11y.atspi.Registry", atspiRoot})
	if err != nil {
		return atspiRef{}, false
	}
	found := make(chan atspiRef, len(apps)*4+1)
	var wg sync.WaitGroup
	for _, app := range apps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wins, _ := w.children(app)
			for _, win := range wins {
				if s := w.states(win); has(s, stateActive) && has(s, stateShowing) {
					select {
					case found <- win:
					default:
					}
				}
			}
		}()
	}
	go func() { wg.Wait(); close(found) }()
	win, ok := <-found
	if !ok {
		return atspiRef{}, false
	}
	// Two apps that both claim the front would make the list a guess.
	select {
	case other, more := <-found:
		if more && other != win {
			return atspiRef{}, false
		}
	case <-time.After(60 * time.Millisecond):
	case <-w.ctx.Done():
	}
	return win, true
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
	var box struct{ X, Y, W, H int32 }
	if w.call(r, "org.a11y.atspi.Component.GetExtents", uint32(0)).Store(&box) != nil {
		w.cut() // it is there, but nobody knows where
		return atspiNode{}, false
	}
	n := atspiNode{Role: role, X: int(box.X), Y: int(box.Y), W: int(box.W), H: int(box.H)}
	var name dbus.Variant
	if w.call(r, "org.freedesktop.DBus.Properties.Get", atspiAccessible, "Name").Store(&name) == nil {
		n.Name, _ = name.Value().(string)
	}
	if role == "entry" || role == "text" {
		_ = w.call(r, "org.a11y.atspi.Text.GetText", int32(0), int32(atspiMaxText)).Store(&n.Value)
	}
	return n, true
}
