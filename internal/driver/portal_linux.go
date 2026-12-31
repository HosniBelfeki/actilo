//go:build linux

package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// The desktop portal is the only way to control a Wayland desktop that works
// on GNOME and KDE alike. The desktop itself asks the user, shows that the
// screen is shared, and can end it at any time.
const (
	portalName    = "org.freedesktop.portal.Desktop"
	portalPath    = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalRemote  = "org.freedesktop.portal.RemoteDesktop"
	portalCast    = "org.freedesktop.portal.ScreenCast"
	portalShot    = "org.freedesktop.portal.Screenshot"
	portalRequest = "org.freedesktop.portal.Request"
	portalSession = "org.freedesktop.portal.Session"
	portalBackend = "org.freedesktop.impl.portal.desktop"

	// portalAppID names Actilo in the desktop's own dialogs and settings. It is
	// the name of the installed .desktop file.
	portalAppID = "io.github.actilo"

	portalAskTime  = 2 * time.Minute  // the user reads a dialog
	portalCallTime = 10 * time.Second // the desktop answers by itself

	deviceKeyboard = 1
	devicePointer  = 2
)

var (
	errPortalDenied = errors.New("screen control was not allowed. Restart Actilo to be asked again, and turn on remote interaction in the dialog")
	errPortalFailed = errors.New("the desktop could not start screen control. Its own log says why. Restart Actilo to try again")
	errPortalClosed = errors.New("screen control was ended from the desktop. Restart Actilo to allow it again")
)

// portal holds the one session in which the user allowed Actilo to see and
// control the screen.
type portal struct {
	tokenFile string // lets the next start go without a dialog

	mu      sync.Mutex
	conn    *dbus.Conn
	opening chan struct{} // closed when the attempt that is running ends
	session dbus.ObjectPath
	stream  uint32
	w, h    int   // size of the shared monitor, in the desktop's own units
	err     error // final: the user said no, or ended the session

	clipboard bool          // the user allowed the clipboard too
	offered   string        // what Actilo put on it
	owner     bool          // it still holds that
	readable  string        // the kind of text another app put on it, or ""
	taken     chan struct{} // an app read it
	serial    int
	unwatch   chan struct{} // closed when the session was lost
}

// portalVersion returns the version of a portal interface, or an error when
// this desktop does not have it.
func portalVersion(ctx context.Context, conn *dbus.Conn, iface string) (uint32, error) {
	ctx, cancel := context.WithTimeout(ctx, portalCallTime)
	defer cancel()
	var v dbus.Variant
	if err := conn.Object(portalName, portalPath).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, iface, "version").Store(&v); err != nil {
		return 0, err
	}
	n, _ := v.Value().(uint32)
	return n, nil
}

func (p *portal) bus() (*dbus.Conn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn != nil && p.conn.Connected() {
		return p.conn, nil
	}
	conn, err := sessionBus()
	if err != nil {
		return nil, fmt.Errorf("the session bus of this desktop cannot be reached: %w", err)
	}
	// Newer portals want to know who asks. It must be the first call, and older
	// ones do not have it.
	ctx, cancel := context.WithTimeout(context.Background(), portalCallTime)
	defer cancel()
	_ = conn.Object(portalName, portalPath).CallWithContext(ctx, "org.freedesktop.host.portal.Registry.Register", 0, portalAppID, map[string]dbus.Variant{}).Err
	p.conn = conn
	return conn, nil
}

// request makes a portal call and waits for its answer, which comes later as a
// signal. When ctx ends first, the dialog is taken off the screen.
func (p *portal) request(ctx context.Context, conn *dbus.Conn, method string, options map[string]dbus.Variant, args ...any) (map[string]dbus.Variant, error) {
	p.mu.Lock()
	p.serial++
	token := fmt.Sprintf("actilo%d_%d", os.Getpid(), p.serial)
	p.mu.Unlock()
	if options == nil {
		options = map[string]dbus.Variant{}
	}
	options["handle_token"] = dbus.MakeVariant(token)
	names := conn.Names()
	if len(names) == 0 {
		return nil, errors.New("not connected to the session bus")
	}
	sender := strings.ReplaceAll(strings.TrimPrefix(names[0], ":"), ".", "_")
	path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + token)

	// Listen before calling, because the answer can come at once.
	signals := make(chan *dbus.Signal, 32)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	match := []dbus.MatchOption{dbus.WithMatchSender(portalName), dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(portalRequest), dbus.WithMatchMember("Response")}
	if err := conn.AddMatchSignalContext(ctx, match...); err != nil {
		return nil, err
	}
	defer func() { _ = conn.RemoveMatchSignal(match...) }()

	var handle dbus.ObjectPath
	if err := conn.Object(portalName, portalPath).CallWithContext(ctx, method, 0, append(args, options)...).Store(&handle); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			_ = conn.Object(portalName, path).Call(portalRequest+".Close", dbus.FlagNoReplyExpected).Err
			return nil, ctx.Err()
		case <-conn.Context().Done():
			return nil, errors.New("the connection to the desktop was lost")
		case sig := <-signals:
			if sig == nil || sig.Path != path || sig.Name != portalRequest+".Response" {
				continue
			}
			var code uint32
			var results map[string]dbus.Variant
			if err := dbus.Store(sig.Body, &code, &results); err != nil {
				return nil, err
			}
			switch code {
			case 0:
				return results, nil
			case 1:
				return nil, errPortalDenied
			default: // nobody was asked, or the desktop gave up
				return nil, errPortalFailed
			}
		}
	}
}

// open returns when the user has allowed control. The dialog belongs to the
// app and not to one caller: a caller that gives up does not close it, and
// others wait for the same answer. A no is final until Actilo restarts, so
// that the live preview does not ask again and again.
func (p *portal) open(ctx context.Context) error {
	p.mu.Lock()
	if p.err != nil || p.session != "" {
		defer p.mu.Unlock()
		return p.err
	}
	wait := p.opening
	if wait == nil {
		wait = make(chan struct{})
		p.opening = wait
		go func() {
			err := p.start()
			p.mu.Lock()
			switch {
			case errors.Is(err, errPortalFailed):
				p.err = errPortalFailed
			case errors.Is(err, errPortalDenied), errors.Is(err, context.DeadlineExceeded):
				p.err = errPortalDenied
			}
			p.opening = nil
			p.mu.Unlock()
			close(wait)
		}()
	}
	p.mu.Unlock()
	select {
	case <-wait:
	case <-ctx.Done():
		return ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	if p.session == "" {
		return errors.New("the desktop did not open a screen control session")
	}
	return nil
}

func (p *portal) start() error {
	ctx, cancel := context.WithTimeout(context.Background(), portalAskTime)
	defer cancel()
	conn, err := p.bus()
	if err != nil {
		return err
	}
	version, err := portalVersion(ctx, conn, portalRemote)
	if err != nil {
		return err
	}
	res, err := p.request(ctx, conn, portalRemote+".CreateSession", map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant(fmt.Sprintf("actilo%d", os.Getpid()))})
	if err != nil {
		return err
	}
	handle, _ := res["session_handle"].Value().(string)
	session := dbus.ObjectPath(handle)
	if !session.IsValid() {
		return errors.New("the desktop gave no session")
	}
	closed := make(chan *dbus.Signal, 32)
	conn.Signal(closed)
	fail := func(err error) error {
		conn.RemoveSignal(closed)
		_ = conn.Object(portalName, session).Call(portalSession+".Close", dbus.FlagNoReplyExpected).Err
		return err
	}
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchObjectPath(session), dbus.WithMatchInterface(portalSession), dbus.WithMatchMember("Closed")); err != nil {
		return fail(err)
	}
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchObjectPath(portalPath), dbus.WithMatchInterface(portalClipboard)); err != nil {
		return fail(err)
	}
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg0Namespace(portalBackend)); err != nil {
		return fail(err)
	}

	devices := map[string]dbus.Variant{"types": dbus.MakeVariant(uint32(deviceKeyboard | devicePointer))}
	if version >= 2 {
		devices["persist_mode"] = dbus.MakeVariant(uint32(2))
		if token := p.readToken(); token != "" {
			devices["restore_token"] = dbus.MakeVariant(token)
		}
	}
	if _, err := p.request(ctx, conn, portalRemote+".SelectDevices", devices, session); err != nil {
		return fail(err)
	}
	// One monitor: its stream says where a position on the screen is.
	if _, err := p.request(ctx, conn, portalCast+".SelectSources", map[string]dbus.Variant{"types": dbus.MakeVariant(uint32(1)), "multiple": dbus.MakeVariant(false)}, session); err != nil {
		return fail(err)
	}
	// Not every desktop has it. Without it, typing works as far as the keyboard
	// layout goes.
	_ = conn.Object(portalName, portalPath).CallWithContext(ctx, portalClipboard+".RequestClipboard", 0, session, map[string]dbus.Variant{}).Err
	res, err = p.request(ctx, conn, portalRemote+".Start", nil, session, "")
	if err != nil {
		return fail(err)
	}
	// A token works once. Keep the new one, or drop the used one.
	token, _ := res["restore_token"].Value().(string)
	p.writeToken(token)

	granted, _ := res["devices"].Value().(uint32)
	var streams []struct {
		Node  uint32
		Props map[string]dbus.Variant
	}
	if v, ok := res["streams"]; ok {
		_ = v.Store(&streams)
	}
	var size struct{ W, H int32 }
	if len(streams) == 1 {
		if v, ok := streams[0].Props["size"]; ok {
			_ = v.Store(&size)
		}
	}
	if granted&(deviceKeyboard|devicePointer) != deviceKeyboard|devicePointer || size.W <= 0 || size.H <= 0 {
		p.writeToken("") // ask again next time, not the same answer
		return fail(errPortalDenied)
	}

	clipboard, _ := res["clipboard_enabled"].Value().(bool)

	p.mu.Lock()
	p.session, p.stream, p.w, p.h = session, streams[0].Node, int(size.W), int(size.H)
	p.clipboard, p.taken = clipboard, make(chan struct{}, 8)
	p.owner, p.offered, p.readable = false, "", ""
	p.unwatch = make(chan struct{})
	go p.watch(conn, session, closed, p.unwatch)
	p.mu.Unlock()
	return nil
}

// watch answers apps that read the clipboard, and waits for the end of the
// session. The user ended it, so it stays ended: the saved permission goes too,
// and the next start asks again.
func (p *portal) watch(conn *dbus.Conn, session dbus.ObjectPath, signals chan *dbus.Signal, lost chan struct{}) {
	defer conn.RemoveSignal(signals)
	for {
		select {
		case <-lost:
			return
		case <-conn.Context().Done():
		case sig := <-signals:
			if sig != nil && backendGone(sig) {
				p.forget(session)
				return
			}
			if sig != nil && sig.Path == portalPath {
				p.clipboardSignal(conn, session, sig)
				continue
			}
			if sig != nil && (sig.Path != session || sig.Name != portalSession+".Closed") {
				continue
			}
			if sig != nil { // nil: the connection was lost, nobody said no
				p.writeToken("")
			}
		}
		p.mu.Lock()
		p.session, p.err = "", errPortalClosed
		p.mu.Unlock()
		return
	}
}

// size is the size of the shared monitor, or zero before control is allowed.
func (p *portal) size() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session == "" {
		return 0, 0
	}
	return p.w, p.h
}

// notify sends one input event.
func (p *portal) notify(ctx context.Context, method string, args ...any) error {
	p.mu.Lock()
	conn, session, err := p.conn, p.session, p.err
	p.mu.Unlock()
	if err != nil {
		return err
	}
	if session == "" {
		return errors.New("the connection to the desktop was lost; try again")
	}
	ctx, cancel := context.WithTimeout(ctx, portalCallTime)
	defer cancel()
	all := append([]any{session, map[string]dbus.Variant{}}, args...)
	if err := conn.Object(portalName, portalPath).CallWithContext(ctx, portalRemote+".Notify"+method, 0, all...).Err; err != nil {
		p.checkLost(session, err)
		return fmt.Errorf("the desktop refused the input: %w", err)
	}
	return nil
}

// checkLost forgets a session that the portal does not know any more, because
// the portal itself stopped. Nobody ended the sharing, so the next action opens
// a new session with the permission that was kept. The failed action is not
// repeated: nobody knows how far it got.
func (p *portal) checkLost(session dbus.ObjectPath, err error) {
	var e dbus.Error
	if !errors.As(err, &e) {
		return
	}
	switch e.Name {
	case "org.freedesktop.DBus.Error.NoReply", "org.freedesktop.DBus.Error.Disconnected", "org.freedesktop.DBus.Error.ServiceUnknown":
	default:
		if !strings.Contains(e.Error(), "Invalid session") {
			return
		}
	}
	p.forget(session)
}

func (p *portal) forget(session dbus.ObjectPath) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session == session {
		p.session = ""
		close(p.unwatch)
	}
}

// backendGone reports whether the part of the portal that belongs to the
// desktop stopped. The one of KDE then takes input for the old session without
// an error, and nothing happens on the screen.
func backendGone(sig *dbus.Signal) bool {
	if sig.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(sig.Body) < 3 {
		return false
	}
	name, _ := sig.Body[0].(string)
	before, _ := sig.Body[1].(string)
	return before != "" && strings.HasPrefix(name, portalBackend+".") && !strings.HasSuffix(name, ".gtk")
}

// pipewire opens the picture stream of the shared monitor.
func (p *portal) pipewire(ctx context.Context) (*os.File, uint32, error) {
	p.mu.Lock()
	conn, session, node := p.conn, p.session, p.stream
	p.mu.Unlock()
	if session == "" {
		return nil, 0, errPortalClosed
	}
	ctx, cancel := context.WithTimeout(ctx, portalCallTime)
	defer cancel()
	var fd dbus.UnixFD
	if err := conn.Object(portalName, portalPath).CallWithContext(ctx, portalCast+".OpenPipeWireRemote", 0, session, map[string]dbus.Variant{}).Store(&fd); err != nil {
		return nil, 0, err
	}
	return os.NewFile(uintptr(fd), "pipewire"), node, nil
}

func (p *portal) readToken() string {
	if p.tokenFile == "" {
		return ""
	}
	b, err := os.ReadFile(p.tokenFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// writeToken keeps the permission for the next start, readable by the user
// only. An empty token removes it. Without the file the desktop asks again,
// so an error here is not worth stopping for.
func (p *portal) writeToken(token string) {
	if p.tokenFile == "" {
		return
	}
	if token == "" {
		_ = os.Remove(p.tokenFile)
		return
	}
	if os.MkdirAll(filepath.Dir(p.tokenFile), 0o700) == nil {
		_ = os.WriteFile(p.tokenFile, []byte(token+"\n"), 0o600)
	}
}
