//go:build windows

package driver

import (
	"context"
	"image"
	"math"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetDpiForSystem       = focusUser32.NewProc("GetDpiForSystem")
	procSystemParametersInfoW = focusUser32.NewProc("SystemParametersInfoW")
	procDwmFlush              = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmFlush")
	procGdiFlush              = windows.NewLazySystemDLL("gdi32.dll").NewProc("GdiFlush")
)

const (
	spiGetWorkArea            = 0x0030
	spiGetClientAreaAnimation = 0x1042

	presenceClass = "ActiloPresence"
)

// windowsPresence draws the presence layer with a few small click-through
// windows, so animating it costs next to nothing.
type windowsPresence struct {
	mu        sync.Mutex
	running   bool
	view      PresenceView
	shownAt   time.Time // zero while hidden
	idleSince time.Time
	motion    glide
	placed    bool // the agent's cursor has a position
	news      []news
	clickedAt time.Time
	clickedX  float64
	clickedY  float64
	reduced   bool // the user turned animations off in Windows
	wake      chan struct{}

	takeoverPx float64
	own        func() uintptr // the agent's window on a shared desktop
	waiting    bool           // a step waits for the person to stop
}

// news is something that sends a swell around the frame.
type news struct {
	x, y  float64
	badge bool // it starts at the badge instead of at (x, y)
	at    time.Time
	size  float64
}

func newWindowsPresence() *windowsPresence {
	return &windowsPresence{wake: make(chan struct{}, 1)}
}

// StartPresence turns the presence layer on. It stays invisible until the
// first SetPresence.
func (w *WindowsDriver) StartPresence(ctx context.Context, takeoverPx int) {
	p := w.presence
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return
	}
	p.running = true
	p.takeoverPx = float64(takeoverPx)
	p.reduced = !clientAnimations()
	if w.share.on.Load() {
		p.takeoverPx = math.Inf(1) // the person may move the mouse
		p.own = func() uintptr { h, _ := w.ownWindow(); return h }
	}
	p.mu.Unlock()
	if w.overlay != nil {
		w.overlay.setGuidesOnly(true)
	}
	go p.run(ctx)
}

// SetPresence updates what the presence layer shows.
func (w *WindowsDriver) SetPresence(v PresenceView) { w.presence.set(v) }

// GlideTo moves the agent's cursor to a point. The real mouse stays where it
// is. It returns ErrUserTookOver when the user moves the mouse meanwhile.
func (w *WindowsDriver) GlideTo(ctx context.Context, px, py int) error {
	p := w.presence
	start, err := w.CursorPosition(ctx)
	if err != nil {
		return nil // no position to compare with; the click itself still works
	}
	end, limit, on := p.glideTo(start, px, py)
	if !on || w.share.on.Load() {
		// On a shared desktop the mouse does not stop the agent, so there is
		// nothing to watch for. The cursor catches up while the step runs.
		return nil
	}
	for time.Now().Before(end) {
		if err := sleepCtx(ctx, min(15*time.Millisecond, time.Until(end))); err != nil {
			return err
		}
		if cur, err := w.CursorPosition(ctx); err == nil &&
			math.Hypot(float64(cur.X-start.X), float64(cur.Y-start.Y)) > limit {
			return ErrUserTookOver
		}
	}
	return nil
}

func (p *windowsPresence) set(v PresenceView) {
	now := time.Now()
	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return
	}
	if p.shownAt.IsZero() || presenceAlpha(now, p.shownAt, p.idleSince, p.view.Active) <= 0 {
		p.shownAt = now
		p.placed = false
	}
	if v.Active && v.Caption != p.view.Caption {
		p.tell(news{badge: true, at: now, size: 0.45})
	}
	p.view = v
	if !v.Active {
		p.idleSince = now
	}
	p.mu.Unlock()
	p.poke()
}

// wait shows that a step waits for the person, until it is called with false.
func (p *windowsPresence) wait(on bool) {
	p.mu.Lock()
	changed := p.waiting != on
	p.waiting = on
	p.mu.Unlock()
	if changed {
		p.poke()
	}
}

// caption changes the wording only, for a task that reports its own steps.
func (p *windowsPresence) caption(text string) {
	p.mu.Lock()
	changed := p.running && p.view.Active && p.view.Caption != text
	if changed {
		p.view.Caption = text
	}
	p.mu.Unlock()
	if changed {
		p.poke()
	}
}

func (p *windowsPresence) glideTo(from Point, px, py int) (end time.Time, limit float64, on bool) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running || !p.view.Active {
		return now, 0, false
	}
	x, y := float64(from.X), float64(from.Y)
	if p.placed {
		x, y = p.motion.at(now)
	}
	p.motion = newGlide(x, y, float64(px), float64(py), now, p.reduced)
	p.placed = true
	p.poke()
	return now.Add(p.motion.dur), p.takeoverPx, true
}

// follow moves the agent's cursor along with a movement of the real mouse.
func (p *windowsPresence) follow(px, py int) {
	p.mu.Lock()
	if p.running && p.view.Active {
		now := time.Now()
		x, y := float64(px), float64(py)
		if p.placed {
			x, y = p.motion.at(now)
		}
		p.placed = true
		p.motion = newGlide(x, y, float64(px), float64(py), now, p.reduced)
	}
	p.mu.Unlock()
	p.poke()
}

// press shows a press that the app made by itself, without the mouse.
func (p *windowsPresence) press(px, py int) {
	p.follow(px, py)
	p.click()
}

func (p *windowsPresence) click() {
	p.mu.Lock()
	if p.running && !p.reduced {
		p.clickedAt, p.clickedX, p.clickedY = time.Now(), p.motion.toX, p.motion.toY
		p.tell(news{x: p.clickedX, y: p.clickedY, at: p.clickedAt, size: 1})
	}
	p.mu.Unlock()
	p.poke()
}

// tell keeps the latest news. The caller holds the lock.
func (p *windowsPresence) tell(n news) {
	p.news = append(p.news, n)
	if len(p.news) > maxSwells {
		p.news = append(p.news[:0], p.news[1:]...)
	}
}

func (p *windowsPresence) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// layer is one click-through window and the picture it shows.
type layer struct {
	canvas
	hwnd, dc, bmp, old uintptr
	x, y               int
	shown              bool
	lastX, lastY       int
	lastAlpha          byte
	dirty              bool
	above              uintptr // the window it is kept right above, 0 for the top
}

func newLayer(hInst uintptr, cls *uint16) *layer {
	title, _ := windows.UTF16PtrFromString("Actilo presence")
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExTopMost|wsExLayered|wsExTransparent|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), wsPopup,
		0, 0, 1, 1, 0, 0, hInst, 0)
	if hwnd == 0 {
		return nil
	}
	if os.Getenv("ACTILO_SHOW_UI_IN_CAPTURE") != "1" {
		_, _, _ = procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeFromCapture)
	}
	return &layer{hwnd: hwnd}
}

// newDIB makes a picture that both Go and GDI can draw on.
func newDIB(w, h int) (dc, bmp, old uintptr, pix []byte) {
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	dc, _, _ = procCreateCompatibleDC.Call(screen)
	if dc == 0 {
		return 0, 0, 0, nil
	}
	bi := bitmapInfo{BmiHeader: bitmapInfoHeader{
		BiSize: uint32(unsafe.Sizeof(bitmapInfoHeader{})), BiWidth: int32(w), BiHeight: -int32(h), BiPlanes: 1, BiBitCount: 32,
	}}
	var bits unsafe.Pointer
	bmp, _, _ = procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		_, _, _ = procDeleteDC.Call(dc)
		return 0, 0, 0, nil
	}
	old, _, _ = procSelectObject.Call(dc, bmp)
	return dc, bmp, old, unsafe.Slice((*byte)(bits), w*h*4)
}

func freeDIB(dc, bmp, old uintptr) {
	if dc == 0 {
		return
	}
	_, _, _ = procSelectObject.Call(dc, old)
	_, _, _ = procDeleteObject.Call(bmp)
	_, _, _ = procDeleteDC.Call(dc)
}

// resize gives the layer a picture of the given size. It reports false when
// Windows has no memory for it.
func (l *layer) resize(w, h int) bool {
	l.dirty = true
	if l.dc != 0 && l.w == w && l.h == h {
		return true
	}
	freeDIB(l.dc, l.bmp, l.old)
	l.dc, l.bmp, l.old, l.pix = newDIB(w, h)
	l.w, l.h = w, h
	return l.dc != 0
}

// present shows the picture at (x, y), and does nothing when nothing changed.
func (l *layer) present(x, y int, alpha float64) {
	a := byte(math.Round(255 * clamp01(alpha)))
	if a == 0 || l.dc == 0 {
		l.hide()
		return
	}
	if l.shown && !l.dirty && l.lastX == x && l.lastY == y && l.lastAlpha == a {
		return
	}
	dst, src := winPoint{int32(x), int32(y)}, winPoint{}
	size := winSize{Cx: int32(l.w), Cy: int32(l.h)}
	bf := blendFunction{SourceConstantAlpha: a, AlphaFormat: 1}
	_, _, _ = procUpdateLayeredWindow.Call(l.hwnd, 0, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&size)),
		l.dc, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&bf)), ulwAlpha)
	if !l.shown {
		_, _, _ = procShowWindow.Call(l.hwnd, swShowNA)
		l.shown = true
		l.toTop()
	}
	l.lastX, l.lastY, l.lastAlpha, l.dirty = x, y, a, false
}

// noMove keeps the place, the size and the focus: SWP_NOSIZE | SWP_NOMOVE |
// SWP_NOACTIVATE.
const noMove = 0x0013

// toTop puts the layer above every window, also the ones always on top.
func (l *layer) toTop() {
	_, _, _ = procSetWindowPos.Call(l.hwnd, ^uintptr(0), 0, 0, 0, 0, noMove)
	l.above = 0
}

// keepAbove puts the layer right above one window, so whatever covers that
// window covers the layer too.
func (l *layer) keepAbove(h uintptr) {
	if !l.shown {
		return
	}
	if l.above == h {
		// Still between the window and the next one of somebody else?
		at := h
		for range 12 {
			at, _, _ = procGetWindowNext.Call(at, gwHwndPrev)
			if at == l.hwnd {
				return
			}
			if at == 0 || !isOwnWindow(at) {
				break
			}
		}
	}
	const notTopmost = ^uintptr(1)
	_, _, _ = procSetWindowPos.Call(l.hwnd, notTopmost, 0, 0, 0, 0, noMove)
	prev, _, _ := procGetWindowNext.Call(h, gwHwndPrev) // the window right above h
	_, _, _ = procSetWindowPos.Call(l.hwnd, prev, 0, 0, 0, 0, noMove)
	l.above = h
}

func (l *layer) hide() {
	if l.shown {
		_, _, _ = procShowWindow.Call(l.hwnd, swHideF)
		l.shown = false
	}
}

func (l *layer) close() {
	freeDIB(l.dc, l.bmp, l.old)
	l.dc = 0
	_, _, _ = procDestroyWindow.Call(l.hwnd)
}

// run owns the windows and draws until ctx ends.
func (p *windowsPresence) run(ctx context.Context) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	cls, _ := windows.UTF16PtrFromString(presenceClass)
	wc := wndClassExW{
		CbSize: uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc: syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
			r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
			return r
		}),
		HInstance:     hInst,
		LpszClassName: cls,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	// Four frame strips, then the target outline, the badge, the splash of a
	// click and the cursor, from bottom to top.
	layers := make([]*layer, 0, 8)
	defer func() {
		for _, l := range layers {
			l.close()
		}
		p.mu.Lock()
		p.running = false
		p.mu.Unlock()
	}()
	for range 8 {
		l := newLayer(hInst, cls)
		if l == nil {
			return
		}
		layers = append(layers, l)
	}
	s := &scene{frame: layers[:4], target: layers[4], badge: layers[5], splash: layers[6], cursor: layers[7]}

	for {
		pumpMessages()
		began := time.Now()
		wait := s.draw(p)
		if wait == nextRefresh {
			if ctx.Err() != nil {
				return
			}
			waitRefresh(began)
			continue
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-p.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// nextRefresh asks for the next picture in step with the screen. A timer
// drifts against the refresh of the screen, which shows as stutter.
const nextRefresh = time.Duration(-1)

// waitRefresh returns right after the screen was refreshed, at least 12 ms
// after the last picture: 60 pictures a second on a 60 Hz screen, 72 on 144 Hz.
func waitRefresh(began time.Time) {
	for {
		if r, _, _ := procDwmFlush.Call(); r != 0 {
			time.Sleep(16 * time.Millisecond) // no composition, for example on a locked screen
		}
		if time.Since(began) >= 12*time.Millisecond {
			return
		}
	}
}

func pumpMessages() {
	var msg winMsg
	for {
		if has, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove); has == 0 {
			return
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// scene remembers what each layer shows, to repaint only what changed.
type scene struct {
	frame                         []*layer
	target, badge, splash, cursor *layer

	scale      float64
	sw, sh     int
	liquid     *liquidFrame
	window     windowTracker
	framed     image.Rectangle // the window the frame was made for
	pending    image.Point     // its new size, while that still changes
	resizedAt  time.Time
	revealAt   time.Time
	still      frameLook // what a frame without animation shows
	energy     float64
	drawnAt    time.Time
	targetAt   time.Time
	badgeView  PresenceView
	targetView PresenceView
	cursorKey  struct {
		state         PresenceState
		phase, tx, ty float64
	}
}

// draw paints one frame and returns how long to wait before the next one.
func (s *scene) draw(p *windowsPresence) time.Duration {
	now := time.Now()
	p.mu.Lock()
	v, shownAt, idleSince := p.view, p.shownAt, p.idleSince
	if p.waiting && v.Active {
		v.State, v.Caption, v.Target = PresenceWaiting, "", image.Rectangle{}
	}
	motion, placed, clickedAt, reduced := p.motion, p.placed, p.clickedAt, p.reduced
	clickedX, clickedY, own := p.clickedX, p.clickedY, p.own
	heard := append([]news(nil), p.news...)
	p.mu.Unlock()

	alpha := presenceAlpha(now, shownAt, idleSince, v.Active)
	if alpha <= 0 {
		s.hideAll()
		if shownAt.IsZero() || now.Sub(shownAt) > presenceFade {
			return 250 * time.Millisecond
		}
		return nextRefresh
	}
	sw, sh := winScreenSize()
	scale := displayScale()
	fresh := sw != s.sw || sh != s.sh || scale != s.scale
	if fresh {
		s.sw, s.sh, s.scale = sw, sh, scale
	}

	t := 0.0
	if !reduced {
		t = now.Sub(shownAt).Seconds()
	}
	var aim *glide
	if placed {
		aim = &motion
	}
	s.window.own = own
	win, radius := s.window.find(v.Active, shownAt, aim, image.Rect(0, 0, sw, sh), scale)
	at := s.window.where()
	if at == placeHidden {
		s.hideFrame()
	} else {
		s.drawFrame(v, now, shownAt, heard, win, radius, fresh, reduced, alpha)
	}
	// Behind another window, only the small badge stays in sight.
	behind := at == placeBehind || at == placeHidden

	badgeChanged := s.drawBadge(v, fresh)
	if s.badge.dc != 0 && (badgeChanged || !reduced) {
		paintBars(&s.badge.canvas, v.State, scale, (badgeShadow+badgePad)*scale, t, math.Max(0.12, s.energy))
		s.badge.dirty = true
	}
	// The badge rises into place while it fades in.
	rise := 0.0
	if !reduced {
		rise = 26 * scale * math.Pow(1-clamp01(now.Sub(shownAt).Seconds()/0.45), 3)
	}
	spot := placeBadge(win, workArea(sw, sh), s.badge.w, s.badge.h, scale)
	if behind {
		spot = cornerBadge(workArea(sw, sh), s.badge.w, s.badge.h)
	}
	s.badge.present(spot.X, spot.Y+int(math.Round(rise)), alpha)

	if v.Active && !v.Target.Empty() && at != placeHidden {
		m := int(math.Round(targetMargin * scale))
		if fresh || s.targetView.Target != v.Target || s.targetView.State != v.State {
			if s.target.resize(v.Target.Dx()+2*m, v.Target.Dy()+2*m) {
				paintTarget(&s.target.canvas, v.State, scale)
			}
			s.targetView, s.targetAt = v, now
		}
		s.target.present(v.Target.Min.X-m, v.Target.Min.Y-m, alpha*smooth(now.Sub(s.targetAt).Seconds()/0.14+0.15))
	} else {
		s.target.hide()
		s.targetView = PresenceView{}
	}

	phase := splashPhase(now, clickedAt)
	if phase >= 0 && v.State != PresenceStopped && at != placeHidden {
		if n := splashBox(scale); s.splash.resize(n, n) {
			paintSplash(&s.splash.canvas, v.State, scale, phase)
		}
		s.splash.present(int(math.Round(clickedX))-s.splash.w/2, int(math.Round(clickedY))-s.splash.h/2, alpha)
	} else {
		s.splash.hide()
	}
	if placed && v.State != PresenceStopped && at != placeHidden {
		x, y := motion.at(now)
		// The tail points back to where the cursor was a moment ago.
		bx, by := motion.at(now.Add(-45 * time.Millisecond))
		tx, ty := bx-x, by-y
		if l := math.Hypot(tx, ty); l > 44*scale {
			tx, ty = tx*44*scale/l, ty*44*scale/l
		}
		key := s.cursorKey
		key.state, key.phase, key.tx, key.ty = v.State, phase, tx, ty
		if fresh || !s.cursor.shown || key != s.cursorKey {
			if n := cursorBox(scale); s.cursor.resize(n, n) {
				paintCursor(&s.cursor.canvas, v.State, scale, phase, tx, ty)
			}
			s.cursorKey = key
		}
		s.cursor.present(int(math.Round(x))-s.cursor.w/2, int(math.Round(y))-s.cursor.h/2, alpha)
	} else {
		s.cursor.hide()
	}

	s.stack(at)

	if reduced && alpha == 1 {
		return 100 * time.Millisecond
	}
	return nextRefresh
}

// stack keeps the frame and the agent's cursor with the agent's window: on top
// while it is in front, and covered with it by another window.
func (s *scene) stack(at place) {
	for _, l := range append(append([]*layer(nil), s.frame...), s.target, s.splash, s.cursor) {
		switch {
		case at == placeBehind:
			l.keepAbove(s.window.hwnd)
		case l.shown && l.above != 0:
			l.toTop()
		}
	}
}

// drawFrame paints the waves around the window win.
func (s *scene) drawFrame(v PresenceView, now, shownAt time.Time, heard []news, win image.Rectangle, radius float64, fresh, reduced bool, alpha float64) {
	if win != s.framed && win.Size() == s.framed.Size() && s.liquid != nil {
		s.framed = win // it only moved
	}
	if win != s.framed || fresh || s.liquid == nil {
		// While the user drags a border, the size changes with every picture.
		if s.pending != win.Size() {
			s.pending, s.resizedAt = win.Size(), now
		}
		if s.frame[0].shown && now.Sub(s.resizedAt) < 120*time.Millisecond {
			s.hideFrame()
			return
		}
		if !s.framed.Empty() {
			s.revealAt = now
		}
		s.framed, fresh = win, true
		s.liquid = newLiquidFrame(win.Dx(), win.Dy(), frameScale(win, s.scale), radius)
	}
	if s.revealAt.Before(shownAt) {
		s.revealAt = shownAt
	}
	look := frameLook{state: v.State, reveal: 1, energy: 0.5, now: now}
	if !reduced {
		goal := 0.5
		switch {
		case v.State == PresenceStopped, v.State == PresenceWaiting:
			goal = 0.1
		case v.Active:
			goal = 1
		}
		if !s.drawnAt.IsZero() {
			s.energy += (goal - s.energy) * (1 - math.Exp(-now.Sub(s.drawnAt).Seconds()/0.28))
		}
		s.drawnAt = now
		look.t = now.Sub(shownAt).Seconds()
		look.reveal = smooth(float64(now.Sub(s.revealAt)) / float64(revealTime))
		look.energy = s.energy
		b := s.liquid.border
		for _, n := range heard {
			from := b.at(
				math.Max(0, math.Min(n.x-float64(win.Min.X), b.sw)),
				math.Max(0, math.Min(n.y-float64(win.Min.Y), b.sh)))
			if n.badge {
				from = b.at(b.sw/2, b.sh)
			}
			look.swells = append(look.swells, swell{from: from, start: n.at, size: n.size})
		}
	}
	repaint := fresh || !reduced || s.still.state != v.State || !s.frame[0].shown
	if repaint {
		s.liquid.update(look)
		s.still = look
	}
	for i, b := range frameStrips(win.Dx(), win.Dy(), s.liquid.scale) {
		l := s.frame[i]
		if repaint && l.resize(b[2]-b[0], b[3]-b[1]) {
			s.liquid.paint(i, l.pix)
		}
		l.present(win.Min.X+b[0], win.Min.Y+b[1], alpha)
	}
}

func (s *scene) hideFrame() {
	for _, l := range s.frame {
		l.hide()
	}
}

func (s *scene) hideAll() {
	s.hideFrame()
	s.target.hide()
	s.badge.hide()
	s.splash.hide()
	s.cursor.hide()
	s.energy, s.drawnAt = 0, time.Time{}
}

// drawBadge paints the badge when its text changed, and reports if it did.
func (s *scene) drawBadge(v PresenceView, fresh bool) bool {
	if !fresh && s.badge.dc != 0 && s.badgeView.Agent == v.Agent && s.badgeView.State == v.State && s.badgeView.Caption == v.Caption {
		return false
	}
	s.badgeView = v
	fonts := newBadgeFonts(s.scale)
	defer fonts.close()
	runs := badgeRuns(v)
	lefts, width := placeRuns(runs, s.scale, fonts.width)
	m := int(math.Round(badgeShadow * s.scale))
	h := int(math.Round(badgeHeight * s.scale))
	if !s.badge.resize(width+2*m, h+2*m) {
		return false
	}
	paintBadge(&s.badge.canvas, v.State, s.scale, runs, lefts, fonts.width)
	for i, r := range runs {
		fonts.draw(&s.badge.canvas, r, m+lefts[i])
	}
	return true
}

// badgeFonts measures and draws the text of the badge.
type badgeFonts struct {
	bold, plain, small uintptr
	dc                 uintptr
}

func newBadgeFonts(scale float64) *badgeFonts {
	face, _ := windows.UTF16PtrFromString("Segoe UI")
	font := func(px float64, weight uintptr) uintptr {
		const antialiased = 4
		f, _, _ := procCreateFontW.Call(uintptr(-int32(math.Round(px*scale))), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, antialiased, 0, uintptr(unsafe.Pointer(face)))
		return f
	}
	dc, _, _ := procCreateCompatibleDC.Call(0)
	return &badgeFonts{bold: font(14, 600), plain: font(14, 400), small: font(12, 500), dc: dc}
}

func (f *badgeFonts) close() {
	_, _, _ = procDeleteDC.Call(f.dc)
	for _, h := range []uintptr{f.bold, f.plain, f.small} {
		_, _, _ = procDeleteObject.Call(h)
	}
}

func (f *badgeFonts) pick(r textRun) uintptr {
	switch {
	case r.small:
		return f.small
	case r.bold:
		return f.bold
	default:
		return f.plain
	}
}

func (f *badgeFonts) width(r textRun) int {
	txt, err := windows.UTF16FromString(r.text)
	if err != nil {
		return 0
	}
	old, _, _ := procSelectObject.Call(f.dc, f.pick(r))
	defer procSelectObject.Call(f.dc, old)
	return textWidth(f.dc, txt)
}

// draw writes one run at x, centered in the height of the canvas. GDI knows
// no transparency, so the text is drawn white on black first, and the
// brightness of each pixel becomes the opacity of the letter there.
func (f *badgeFonts) draw(c *canvas, r textRun, x int) {
	txt, err := windows.UTF16FromString(r.text)
	w := f.width(r)
	if err != nil || w <= 0 {
		return
	}
	w += 4
	dc, bmp, old, pix := newDIB(w, c.h)
	if dc == 0 {
		return
	}
	defer freeDIB(dc, bmp, old)
	oldFont, _, _ := procSelectObject.Call(dc, f.pick(r))
	_, _, _ = procSetBkMode.Call(dc, transparentBk)
	_, _, _ = procSetTextColor.Call(dc, 0x00FFFFFF)
	rc := winRect{Right: int32(w), Bottom: int32(c.h)}
	const noPrefix = 0x0800
	_, _, _ = procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&txt[0])), uintptr(len(txt)-1), uintptr(unsafe.Pointer(&rc)), dtVCenter|dtSingleLine|noPrefix)
	_, _, _ = procGdiFlush.Call()
	for yy := range c.h {
		for xx := range w {
			c.over(x+xx, yy, r.color, float64(pix[(yy*w+xx)*4+1])/255)
		}
	}
	_, _, _ = procSelectObject.Call(dc, oldFont)
}

func displayScale() float64 {
	if procGetDpiForSystem.Find() != nil {
		return 1
	}
	dpi, _, _ := procGetDpiForSystem.Call()
	if dpi < 96 {
		return 1
	}
	return float64(dpi) / 96
}

// workArea is the screen without the taskbar.
func workArea(sw, sh int) image.Rectangle {
	var rc winRect
	ok, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&rc)), 0)
	if ok == 0 {
		return image.Rect(0, 0, sw, sh)
	}
	return image.Rect(int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom))
}

// clientAnimations reports the Windows setting "Animation effects".
func clientAnimations() bool {
	on := int32(1)
	_, _, _ = procSystemParametersInfoW.Call(spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&on)), 0)
	return on != 0
}
