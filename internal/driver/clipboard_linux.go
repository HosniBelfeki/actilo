//go:build linux

package driver

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"time"

	"github.com/godbus/dbus/v5"
)

// The clipboard of a portal session. Actilo uses it to write characters that
// the keyboard layout of the desktop does not have: GNOME drops those keys
// without an error.

const portalClipboard = "org.freedesktop.portal.Clipboard"

var clipboardText = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "STRING"}

const maxClipboard = 1 << 20

// offer makes text the content of the clipboard. Apps ask for it later.
func (p *portal) offer(ctx context.Context, text string) error {
	p.mu.Lock()
	conn, session, on := p.conn, p.session, p.clipboard
	p.offered = text
	p.mu.Unlock()
	if session == "" || !on {
		return errors.New("no access to the clipboard")
	}
	ctx, cancel := context.WithTimeout(ctx, portalCallTime)
	defer cancel()
	options := map[string]dbus.Variant{"mime_types": dbus.MakeVariant(clipboardText)}
	if err := conn.Object(portalName, portalPath).CallWithContext(ctx, portalClipboard+".SetSelection", 0, session, options).Err; err != nil {
		return err
	}
	p.mu.Lock()
	p.owner = true
	p.mu.Unlock()
	return nil
}

// clipboardNow returns the text on the clipboard, to put it back later. It is
// "" when there is none, or something else than text.
//
// It only reads what the desktop announced. The portal of GNOME 46 crashes when
// someone reads an empty clipboard, and takes the session with it.
func (p *portal) clipboardNow(ctx context.Context) string {
	p.mu.Lock()
	conn, session, owner, offered, kind := p.conn, p.session, p.owner, p.offered, p.readable
	p.mu.Unlock()
	if owner {
		return offered
	}
	if kind == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var fd dbus.UnixFD
	if conn.Object(portalName, portalPath).CallWithContext(ctx, portalClipboard+".SelectionRead", 0, session, kind).Store(&fd) != nil {
		return ""
	}
	f := os.NewFile(uintptr(fd), "clipboard")
	text := make(chan string, 1)
	go func() {
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxClipboard+1))
		if err != nil || len(b) > maxClipboard {
			b = nil
		}
		text <- string(b)
	}()
	select {
	case s := <-text:
		return s
	case <-ctx.Done():
		return "" // the app that owns it does not answer
	}
}

// textKind picks the kind of text to read from a list of MIME types, or "".
// GNOME 46 puts the list in a structure, against the documentation.
func textKind(list any) string {
	if in, ok := list.([]any); ok && len(in) == 1 {
		list = in[0]
	}
	kinds, _ := list.([]string)
	for _, kind := range clipboardText {
		if slices.Contains(kinds, kind) {
			return kind
		}
	}
	return ""
}

// clipboardSignal answers an app that wants the offered text.
func (p *portal) clipboardSignal(conn *dbus.Conn, session dbus.ObjectPath, sig *dbus.Signal) {
	if len(sig.Body) < 2 || sig.Body[0] != session {
		return
	}
	switch sig.Name {
	case portalClipboard + ".SelectionOwnerChanged":
		options, _ := sig.Body[1].(map[string]dbus.Variant)
		mine, _ := options["session_is_owner"].Value().(bool)
		kind := textKind(options["mime_types"].Value())
		p.mu.Lock()
		p.owner, p.readable = mine, kind
		p.mu.Unlock()
	case portalClipboard + ".SelectionTransfer":
		if len(sig.Body) < 3 {
			return
		}
		serial, _ := sig.Body[2].(uint32)
		p.mu.Lock()
		text := p.offered
		p.mu.Unlock()
		// The app reads at its own pace, so others must not wait for it.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), portalCallTime)
			defer cancel()
			obj := conn.Object(portalName, portalPath)
			var fd dbus.UnixFD
			ok := obj.CallWithContext(ctx, portalClipboard+".SelectionWrite", 0, session, serial).Store(&fd) == nil
			if ok {
				f := os.NewFile(uintptr(fd), "clipboard")
				_, err := io.WriteString(f, text)
				ok = errors.Join(err, f.Close()) == nil
			}
			_ = obj.CallWithContext(ctx, portalClipboard+".SelectionWriteDone", 0, session, serial, ok).Err
			if ok {
				select {
				case p.taken <- struct{}{}:
				default:
				}
			}
		}()
	}
}

// paste writes text through the clipboard, and then puts back the text that
// was there. pasteKey presses the keys that paste.
func (p *portal) paste(ctx context.Context, text string, pasteKey func() error) error {
	before := p.clipboardNow(ctx)
	if err := p.offer(ctx, text); err != nil {
		return err
	}
	defer func() { _ = p.offer(context.Background(), before) }()

	// A clipboard history reads new text at once. Only what is read after the
	// keys counts as the app that has the keyboard.
	if err := sleepCtx(ctx, 120*time.Millisecond); err != nil {
		return err
	}
	for len(p.taken) > 0 {
		<-p.taken
	}
	if err := pasteKey(); err != nil {
		return err
	}
	limit := time.NewTimer(2 * time.Second)
	defer limit.Stop()
	select {
	case <-p.taken:
	case <-limit.C:
		return errors.New("the app did not take the text from the clipboard. The text has characters that this keyboard layout does not have")
	case <-ctx.Done():
		return ctx.Err()
	}
	// Some apps ask more than once, and must not get the old text.
	return sleepCtx(ctx, 250*time.Millisecond)
}
