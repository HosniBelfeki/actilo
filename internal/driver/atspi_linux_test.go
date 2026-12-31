//go:build linux

package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeNode stands for one accessible object of an app.
type fakeNode struct {
	mu               sync.Mutex
	app              string // which app it belongs to
	role, name, text string
	states           uint64
	box              [4]int32
	kids             []atspiRef
	hang, noBox      bool
	actions          []string
	did              string // what was done to it
}

// set changes the node while its app is running.
func (n *fakeNode) set(change func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	change()
}

// done returns what was done to the node, and forgets it.
func (n *fakeNode) done() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	did := n.did
	n.did = ""
	return did
}

func (n *fakeNode) GrabFocus() (bool, *dbus.Error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.did = "focus"
	return true, nil
}

func (n *fakeNode) GetActions() ([]struct{ Name, Description, Keys string }, *dbus.Error) {
	out := []struct{ Name, Description, Keys string }{}
	for _, name := range n.actions {
		out = append(out, struct{ Name, Description, Keys string }{Name: name})
	}
	return out, nil
}

func (n *fakeNode) DoAction(i int32) (bool, *dbus.Error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.did = fmt.Sprint("action ", i)
	return true, nil
}

func (n *fakeNode) GetRoleName() (string, *dbus.Error) {
	if n.hang {
		time.Sleep(4 * time.Second)
	}
	return n.role, nil
}
func (n *fakeNode) GetChildren() ([]atspiRef, *dbus.Error) { return n.kids, nil }
func (n *fakeNode) GetState() ([]uint32, *dbus.Error) {
	return []uint32{uint32(n.states), uint32(n.states >> 32)}, nil
}
func (n *fakeNode) GetText(_, _ int32) (string, *dbus.Error) { return n.text, nil }
func (n *fakeNode) Get(_, _ string) (dbus.Variant, *dbus.Error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return dbus.MakeVariant(n.name), nil
}
func (n *fakeNode) GetExtents(uint32) (struct{ X, Y, W, H int32 }, *dbus.Error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	b := struct{ X, Y, W, H int32 }{n.box[0], n.box[1], n.box[2], n.box[3]}
	if n.noBox {
		return b, dbus.MakeFailedError(errors.New("no position"))
	}
	return b, nil
}

const (
	showing = uint64(1) << stateShowing
	front   = showing | uint64(1)<<stateActive
)

// fakeDesktop runs a private bus with the registry and one app on it. The
// first node of each app is its window.
func fakeDesktop(t *testing.T, nodes ...*fakeNode) *atspiReader {
	t.Helper()
	addr := privateBus(t)
	app, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if _, err := app.RequestName("org.a11y.atspi.Registry", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	export := func(p dbus.ObjectPath, n *fakeNode) {
		for _, iface := range []string{atspiAccessible, "org.a11y.atspi.Component", "org.a11y.atspi.Text", "org.a11y.atspi.Action", "org.freedesktop.DBus.Properties"} {
			if err := app.Export(n, p, iface); err != nil {
				t.Fatal(err)
			}
		}
	}
	me := app.Names()[0]
	path := func(i int) dbus.ObjectPath { return dbus.ObjectPath(fmt.Sprintf("/n%d", i)) }
	windows := map[string]*fakeNode{}
	desk := &fakeNode{role: "desktop frame"}
	for i, n := range nodes {
		if win := windows[n.app]; win != nil {
			win.kids = append(win.kids, atspiRef{me, path(i)})
			continue
		}
		windows[n.app] = n
		root := dbus.ObjectPath(fmt.Sprintf("/app%d", i))
		export(root, &fakeNode{role: "application", name: n.app, kids: []atspiRef{{me, path(i)}}})
		desk.kids = append(desk.kids, atspiRef{me, root})
	}
	for i, n := range nodes {
		export(path(i), n)
	}
	export(atspiRoot, desk)

	client, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &atspiReader{conn: client}
}

func TestAtspiReadsTheWindowInFront(t *testing.T) {
	r := fakeDesktop(t,
		&fakeNode{role: "frame", name: "Mail", states: front},
		&fakeNode{role: "push button", name: "Send", states: showing, box: [4]int32{100, 200, 80, 30}},
		&fakeNode{role: "entry", name: "To", text: "someone", states: showing, box: [4]int32{100, 100, 200, 30}},
		&fakeNode{role: "label", name: "just words", states: showing, box: [4]int32{0, 0, 10, 10}},
		&fakeNode{role: "push button", name: "on another tab", box: [4]int32{1, 1, 5, 5}},
	)
	got, err := r.read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if got[i].Ref == "" {
			t.Errorf("no name for %+v", got[i])
		}
		got[i].Ref = ""
	}
	want := []atspiNode{
		{Role: "entry", Name: "To", Value: "someone", X: 100, Y: 100, W: 200, H: 30},
		{Role: "push button", Name: "Send", X: 100, Y: 200, W: 80, H: 30},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestAtspiSaysWhenItCouldNotRead(t *testing.T) {
	button := func() *fakeNode {
		return &fakeNode{role: "push button", name: "OK", states: showing, box: [4]int32{1, 1, 5, 5}}
	}
	many := []*fakeNode{{role: "frame", states: front}}
	for range atspiMaxControls + 50 {
		many = append(many, button())
	}
	for _, c := range []struct {
		name  string
		nodes []*fakeNode
		want  error
	}{
		{"no window in front", []*fakeNode{{role: "frame", states: showing}, button()}, ErrControlsUnread},
		{"a control without a position", []*fakeNode{{role: "frame", states: front}, button(), {role: "push button", name: "Delete", states: showing, noBox: true}}, ErrControlsPartial},
		{"a control that does not answer", []*fakeNode{{role: "frame", states: front}, button(), {hang: true, states: showing}}, ErrControlsPartial},
		{"a window that does not answer", []*fakeNode{{hang: true, states: front}}, ErrControlsUnread},
		{"too many controls", many, ErrControlsPartial},
		{"a window without controls", []*fakeNode{{role: "frame", states: front}, {role: "panel", states: showing}}, ErrControlsUnread},
		{"an empty web page", []*fakeNode{{role: "frame", states: front}, button(), {role: "document web", states: showing}}, ErrControlsPartial},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			nodes, err := fakeDesktop(t, c.nodes...).read(context.Background())
			if len(nodes) > atspiMaxControls {
				t.Errorf("%d controls, more than %d", len(nodes), atspiMaxControls)
			}
			if !errors.Is(err, c.want) {
				t.Errorf("error = %v, want %v", err, c.want)
			}
			if d := time.Since(start); d > atspiBudget+2*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}

// The panel of GNOME can say that it is active while an app has the keyboard.
func TestAtspiPrefersTheAppOverThePanel(t *testing.T) {
	panel := func() []*fakeNode {
		return []*fakeNode{
			{app: "gnome-shell", role: "window", states: front},
			{app: "gnome-shell", role: "toggle button", name: "Activities", states: showing, box: [4]int32{0, 0, 60, 30}},
		}
	}
	app := func() []*fakeNode {
		return []*fakeNode{
			{app: "mail", role: "frame", name: "Mail", states: front},
			{app: "mail", role: "push button", name: "Send", states: showing, box: [4]int32{10, 50, 60, 30}},
		}
	}
	for range 5 {
		got, err := fakeDesktop(t, append(panel(), app()...)...).readWindow(context.Background())
		if err != nil || got.Title != "Mail" || len(got.Nodes) != 1 || got.Nodes[0].Name != "Send" {
			t.Errorf("window = %+v, %v", got, err)
		}
	}
	// Without another app the panel is read, but an app may be under it.
	got, err := fakeDesktop(t, panel()...).readWindow(context.Background())
	if !errors.Is(err, ErrControlsPartial) || len(got.Nodes) != 1 {
		t.Errorf("panel = %+v, %v", got, err)
	}
	other := &fakeNode{app: "chat", role: "frame", name: "Chat", states: front}
	if _, err := fakeDesktop(t, app()[0], other).readWindow(context.Background()); !errors.Is(err, ErrControlsUnread) {
		t.Errorf("two windows in front: %v", err)
	}
}

// TestAtspiLive reads the real desktop. It only runs by hand.
func TestAtspiLive(t *testing.T) {
	if os.Getenv("ACTILO_TEST_LIVE") == "" {
		t.Skip("set ACTILO_TEST_LIVE=1 to read the real desktop")
	}
	var r atspiReader
	for range 3 {
		start := time.Now()
		nodes, err := r.read(context.Background())
		t.Logf("%d controls in %s, error: %v", len(nodes), time.Since(start).Round(time.Millisecond), err)
		for _, n := range nodes {
			t.Logf("  %+v", n)
		}
	}
	name := os.Getenv("ACTILO_TEST_CLICK")
	if name == "" {
		return
	}
	win, err := r.readWindow(context.Background())
	t.Logf("window %q, box %v, error: %v", win.Title, win.Box, err)
	for _, el := range atspiUnplaced(win.Nodes, true) {
		if el.Label == name {
			t.Logf("click on %q: %v", name, r.press(context.Background(), el))
		}
	}
}
