//go:build windows

package driver

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetLastInputInfo          = focusUser32.NewProc("GetLastInputInfo")
	procPrintWindow               = focusUser32.NewProc("PrintWindow")
	procPostMessageW              = focusUser32.NewProc("PostMessageW")
	procScreenToClient            = focusUser32.NewProc("ScreenToClient")
	procRealChildWindowFromPoint  = focusUser32.NewProc("RealChildWindowFromPoint")
	procIsWindow                  = focusUser32.NewProc("IsWindow")
	procAttachThreadInput         = focusUser32.NewProc("AttachThreadInput")
	procBringWindowToTop          = focusUser32.NewProc("BringWindowToTop")
	procGetTickCount              = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount")
	procQueryFullProcessImageName = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")
)

const (
	gaRootOwner = 3
	gwHwndPrev  = 3

	// userPause is how long the person must leave the keyboard and mouse alone
	// before the agent takes the focus.
	userPause = 700 * time.Millisecond
	// batchHold is the longest time that a batch keeps the focus in one go.
	batchHold = 10 * time.Second
	// touchPause is how long the agent stays away from its window after the
	// person clicked or typed in it, for example to sign in. That takes longer
	// than a pause between two words.
	touchPause = 5 * time.Second
	// userPatience is how long a step waits for such a pause.
	userPatience = 25 * time.Second
	// menuHold is how long the focus stays with the agent while a menu of its
	// window is open. Giving it back would close the menu.
	menuHold = 6 * time.Second
)

// sharing is the state of a shared desktop.
type sharing struct {
	on atomic.Bool

	mu   sync.Mutex
	own  uintptr   // the agent's window, 0 before it has one
	last []Element // the controls listed last, to press one by its position
	loan *loan     // the focus that has to go back

	batch bool // steps that belong together are running

	watching sync.Once
	touched  atomic.Int64 // when the person last used the agent's window, in Unix ms

	browserDir string // the agent's browser profile, "" for the person's browser
	browserPID uint32 // the agent's browser, which also draws while it is covered
}

// loan is what the agent took from the person for a moment.
type loan struct {
	front  uintptr
	cursor Point
	since  time.Time
	timer  *time.Timer // gives it back when nothing else does
}

// ownInput is the time of Actilo's own last input, in the ticks of Windows.
var ownInput atomic.Uint32

func noteOwnInput() {
	t, _, _ := procGetTickCount.Call()
	ownInput.Store(uint32(t))
}

// userQuietFor returns how long the person has not used the keyboard or mouse.
func userQuietFor() time.Duration {
	info := struct{ size, time uint32 }{size: 8}
	if ok, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return time.Hour
	}
	now, _, _ := procGetTickCount.Call()
	own := ownInput.Load()
	if own != 0 && int32(info.time-own) <= 30 {
		return time.Hour // the last input was Actilo's
	}
	return time.Duration(uint32(now)-info.time) * time.Millisecond
}

// userKeyDown reports whether the person holds a key for typing now. Text from
// the agent arrives as a packet and not as a key. Media and browser keys are
// left out: some headsets report theirs as held all the time.
func userKeyDown() bool {
	for vk := uintptr(0x08); vk <= 0xDE; vk++ {
		if vk >= 0xA6 && vk <= 0xB7 {
			continue
		}
		if st, _, _ := procGetAsyncKeyState.Call(vk); st&0x8000 != 0 {
			return true
		}
	}
	return false
}

// waitForPause returns when the person pauses, or ErrUserBusy.
func waitForPause(ctx context.Context, patience time.Duration) error {
	return waitForQuiet(ctx, userPause, patience)
}

func waitForQuiet(ctx context.Context, pause, patience time.Duration) error {
	end := time.Now().Add(patience)
	for {
		// A key that is really held repeats, and each repeat counts as input.
		if quiet := userQuietFor(); quiet >= 4*userPause || quiet >= pause && !userKeyDown() {
			return nil
		}
		if time.Now().After(end) {
			return ErrUserBusy
		}
		if err := sleepCtx(ctx, 40*time.Millisecond); err != nil {
			return err
		}
	}
}

// ShareDesktop turns sharing on.
func (w *WindowsDriver) ShareDesktop(browserDir string) {
	w.share.mu.Lock()
	w.share.browserDir = browserDir
	w.share.mu.Unlock()
	w.share.on.Store(true)
	w.share.watching.Do(func() { go w.watchTouches() })
}

// watchTouches notes when the person clicks or types in the agent's window. It
// only learns that a key or button is down, and keeps nothing else.
func (w *WindowsDriver) watchTouches() {
	for {
		own, _ := w.ownWindow()
		if own == 0 || w.onLoan() || userElsewhere(own) {
			time.Sleep(120 * time.Millisecond)
			continue
		}
		if !ownInputWithin(200*time.Millisecond) && !w.holdsKeys() && (buttonDown() || userKeyDown() && userQuietFor() < userPause) {
			w.share.touched.Store(time.Now().UnixMilli())
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func ownInputWithin(d time.Duration) bool {
	now, _, _ := procGetTickCount.Call()
	own := ownInput.Load()
	return own != 0 && time.Duration(uint32(now)-own)*time.Millisecond < d
}

// buttonDown reports whether a mouse button is down.
func buttonDown() bool {
	for _, vk := range []uintptr{1, 2, 4} {
		if st, _, _ := procGetAsyncKeyState.Call(vk); st&0x8000 != 0 {
			return true
		}
	}
	return false
}

// waitForTurn waits until the person is done in the agent's window, and says
// so on the badge meanwhile.
func (w *WindowsDriver) waitForTurn(ctx context.Context) error {
	left := func() time.Duration {
		return touchPause - time.Since(time.UnixMilli(w.share.touched.Load()))
	}
	if left() <= 0 {
		return nil
	}
	w.presence.wait(true)
	defer w.presence.wait(false)
	for end := time.Now().Add(userPatience); left() > 0; {
		if time.Now().After(end) {
			return ErrUserBusy
		}
		if err := sleepCtx(ctx, min(left(), 100*time.Millisecond)); err != nil {
			return err
		}
	}
	return nil
}

func rootOwner(h uintptr) uintptr {
	r, _, _ := procGetAncestor.Call(h, gaRootOwner)
	return r
}

func windowExists(h uintptr) bool {
	ok, _, _ := procIsWindow.Call(h)
	return h != 0 && ok != 0
}

// ownWindow returns the agent's window. gone is true when it was closed.
func (w *WindowsDriver) ownWindow() (h uintptr, gone bool) {
	if !w.share.on.Load() {
		return 0, false
	}
	w.share.mu.Lock()
	defer w.share.mu.Unlock()
	if w.share.own != 0 && !windowExists(w.share.own) {
		return 0, true
	}
	return w.share.own, false
}

func (w *WindowsDriver) setOwnWindow(h uintptr) {
	if h = rootOwner(h); h == 0 || isOwnWindow(h) {
		return
	}
	w.share.mu.Lock()
	if w.share.own != h {
		w.share.own, w.share.last = h, nil
	}
	w.share.mu.Unlock()
}

// userElsewhere reports whether the person works in another window than the
// agent. A dialog or menu of the agent's window belongs to it.
func userElsewhere(own uintptr) bool {
	front, _, _ := procGetForegroundWindow.Call()
	return own != 0 && front != 0 && rootOwner(front) != own
}

func utf16Of(s string) []uint16 { return utf16.Encode([]rune(s)) }

// Windows lists the app windows, from front to back.
func (w *WindowsDriver) Windows(_ context.Context) ([]Window, error) {
	own, _ := w.ownWindow()
	front, _, _ := procGetForegroundWindow.Call()
	var out []Window
	for _, h := range topWindows() {
		if !isAppWindow(h) {
			continue
		}
		ic, _, _ := procIsIconic.Call(h)
		out = append(out, Window{ID: int64(h), Title: windowTitle(h), App: windowApp(h),
			Front: rootOwner(front) == h, Own: h == own, Minimized: ic != 0})
	}
	return out, nil
}

// UseWindow makes a window the agent's.
func (w *WindowsDriver) UseWindow(_ context.Context, id int64) error {
	h := uintptr(id)
	if !windowExists(h) || !isAppWindow(h) {
		return errors.New("there is no window with this id. List them again")
	}
	w.setOwnWindow(h)
	return nil
}

// OwnWindow returns the agent's window.
func (w *WindowsDriver) OwnWindow(_ context.Context) (Window, bool) {
	h, _ := w.ownWindow()
	if h == 0 {
		return Window{}, false
	}
	ic, _, _ := procIsIconic.Call(h)
	return Window{ID: int64(h), Title: windowTitle(h), App: windowApp(h), Front: !userElsewhere(h), Own: true, Minimized: ic != 0}, true
}

// topWindows returns every top-level window, from front to back.
func topWindows() []uintptr {
	var out []uintptr
	h, _, _ := procGetTopWindow.Call(0)
	for i := 0; h != 0 && i < 4000; i++ {
		out = append(out, h)
		h, _, _ = procGetWindowNext.Call(h, gwHwndNext)
	}
	return out
}

// isAppWindow reports whether h is a window that the person knows as an app.
func isAppWindow(h uintptr) bool {
	if v, _, _ := procIsWindowVisible.Call(h); v == 0 || isOwnWindow(h) || rootOwner(h) != h || windowTitle(h) == "" || isCloaked(h) {
		return false
	}
	if ex, _, _ := procGetWindowLongPtrW.Call(h, gwlExStyle); ex&wsExToolWindowF != 0 {
		return false
	}
	switch windowClass(h) {
	case "Progman", "WorkerW", "Shell_TrayWnd", "ActiloSurface":
		return false
	}
	return true
}

func isCloaked(h uintptr) bool {
	var cloaked uint32
	if procDwmGetWindowAttribute.Find() == nil {
		_, _, _ = procDwmGetWindowAttribute.Call(h, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
	}
	return cloaked != 0
}

func windowTitle(h uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return strings.TrimSpace(windows.UTF16ToString(buf[:n]))
}

// windowExe returns the program that owns a window, in small letters.
func windowExe(h uintptr) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, windowPID(h))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if ok, _, _ := procQueryFullProcessImageName.Call(uintptr(p), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); ok == 0 {
		return ""
	}
	return strings.ToLower(windows.UTF16ToString(buf[:n]))
}

func windowApp(h uintptr) string {
	return strings.TrimSuffix(filepath.Base(windowExe(h)), ".exe")
}

// family returns the agent's window with its dialogs and menus, from back to
// front.
func family(own uintptr) []uintptr {
	var out []uintptr
	for _, h := range topWindows() {
		if v, _, _ := procIsWindowVisible.Call(h); v == 0 || isCloaked(h) {
			continue
		}
		owner := rootOwner(h)
		// Some apps give their menus to a hidden window instead of their own.
		stray := owner != own && windowTitle(h) == "" && windowPID(h) == windowPID(own) && !isAppWindow(owner)
		if h == own || owner == own || stray {
			out = append([]uintptr{h}, out...)
		}
	}
	return out
}

// menuOpen reports whether a menu or a list of the agent's window is open.
func menuOpen(own uintptr) bool {
	thread, _, _ := procGetWindowThreadProcessID.Call(own, 0)
	info := guiThreadInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := procGetGUIThreadInfo.Call(thread, uintptr(unsafe.Pointer(&info))); ok != 0 && info.Flags&(0x4|0x8|0x10) != 0 {
		return true // GUI_INMENUMODE, GUI_SYSTEMMENUMODE, GUI_POPUPMENUMODE
	}
	// Apps that draw their own menus use small windows without a title.
	return len(controlWindows(own)) > 1
}

// activate brings a window to the front. Windows lets only the program with
// the latest input do that, so an empty mouse input goes first.
func activate(h uintptr) bool {
	if ic, _, _ := procIsIconic.Call(h); ic != 0 {
		_, _, _ = procShowWindowFocus.Call(h, 9) // SW_RESTORE
	}
	target := lastPopup(h)
	for try := range 3 {
		in := mouseInputStruct(0, 0, 0, mouseEventMove)
		_, _, _ = procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
		noteOwnInput()
		if try > 0 {
			attachToFront(func() { _, _, _ = procBringWindowToTop.Call(target) })
		}
		_, _, _ = procSetForegroundWindow.Call(target)
		for range 12 {
			if !userElsewhere(rootOwner(h)) {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return false
}

func attachToFront(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	front, _, _ := procGetForegroundWindow.Call()
	theirs, _, _ := procGetWindowThreadProcessID.Call(front, 0)
	mine := uintptr(windows.GetCurrentThreadId())
	if theirs == 0 || theirs == mine {
		fn()
		return
	}
	_, _, _ = procAttachThreadInput.Call(mine, theirs, 1)
	defer procAttachThreadInput.Call(mine, theirs, 0)
	fn()
}

// lastPopup returns the dialog that is open on top of a window, or the window.
func lastPopup(h uintptr) uintptr {
	fam := family(h)
	for i := len(fam) - 1; i >= 0; i-- {
		if windowTitle(fam[i]) != "" {
			return fam[i]
		}
	}
	return h
}

// controlWindows returns the windows whose controls the agent can use now: the
// front dialog, or the window itself, with the menus that are open.
func controlWindows(own uintptr) []uintptr {
	main := lastPopup(own)
	out := []uintptr{main}
	for _, h := range family(own) {
		if h == main || windowTitle(h) != "" {
			continue
		}
		if b, ok := windowBounds(h); ok && b.Dx() > 20 && b.Dy() > 20 {
			out = append(out, h)
		}
	}
	return out
}

// responds reports whether an app still handles what is sent to its window. A
// frozen one would hold up everything that waits for its answer.
func responds(h uintptr) bool {
	var res uintptr
	ok, _, _ := procSendMsgTimeoutW.Call(h, 0, 0, 0, smtoAbortIfHung, 2500, uintptr(unsafe.Pointer(&res))) // WM_NULL
	return ok != 0
}

// withFocus runs fn with the agent's window in front. When the person works
// elsewhere, it first waits for a pause, and afterwards puts their window and
// their mouse back.
func (w *WindowsDriver) withFocus(ctx context.Context, fn func() error) error {
	if !w.share.on.Load() {
		return fn()
	}
	own, gone := w.ownWindow()
	if gone {
		return ErrWindowGone
	}
	if w.batchMustYield() {
		w.giveBack(own)
	}
	if !w.onLoan() {
		if err := w.waitForTurn(ctx); err != nil {
			return err
		}
		if err := waitForPause(ctx, userPatience); err != nil {
			return err
		}
	}
	if own == 0 {
		return ErrNoWindow
	}
	if !responds(own) {
		return ErrNotResponding
	}
	if err := w.borrow(ctx, own); err != nil {
		return err
	}
	err := fn()
	w.share.mu.Lock()
	more := w.share.batch
	w.share.mu.Unlock()
	if !more {
		w.settleLoan(own)
	}
	return err
}

// Batch runs steps that belong together with one change of the focus.
func (w *WindowsDriver) Batch(fn func()) {
	set := func(on bool) {
		w.share.mu.Lock()
		w.share.batch = on
		w.share.mu.Unlock()
	}
	set(true)
	defer func() {
		set(false)
		if own, _ := w.ownWindow(); own != 0 {
			w.settleLoan(own)
		}
	}()
	fn()
}

// batchMustYield reports whether the person used the keyboard or the mouse
// since the last step of a batch, or has waited long enough.
func (w *WindowsDriver) batchMustYield() bool {
	w.share.mu.Lock()
	l, on := w.share.loan, w.share.batch
	w.share.mu.Unlock()
	return on && l != nil && (userQuietFor() < 2*time.Second || time.Since(l.since) > batchHold)
}

func (w *WindowsDriver) onLoan() bool {
	w.share.mu.Lock()
	defer w.share.mu.Unlock()
	return w.share.loan != nil
}

func (w *WindowsDriver) borrow(ctx context.Context, own uintptr) error {
	w.share.mu.Lock()
	if l := w.share.loan; l != nil {
		if l.timer != nil {
			l.timer.Stop()
			l.timer = nil
		}
		w.share.mu.Unlock()
		if !userElsewhere(own) {
			return nil
		}
		w.giveBack(own) // the person went on elsewhere meanwhile
		w.share.mu.Lock()
	}
	w.share.mu.Unlock()
	if !userElsewhere(own) {
		return nil
	}
	front, _, _ := procGetForegroundWindow.Call()
	cur, err := w.CursorPosition(ctx)
	if err != nil {
		return err
	}
	if !activate(own) {
		return errors.New("Windows did not let your window come to the front. Send the step again")
	}
	w.share.mu.Lock()
	w.share.loan = &loan{front: front, cursor: cur, since: time.Now()}
	w.share.mu.Unlock()
	return sleepCtx(ctx, 60*time.Millisecond) // the app puts the focus back in its field
}

// settleLoan gives the focus back, now or when an open menu is done.
func (w *WindowsDriver) settleLoan(own uintptr) {
	w.share.mu.Lock()
	l := w.share.loan
	w.share.mu.Unlock()
	if l == nil {
		return
	}
	time.Sleep(90 * time.Millisecond) // let the app take the input and open its menu
	for range 8 {
		if !menuOpen(own) {
			w.giveBack(own)
			return
		}
		time.Sleep(50 * time.Millisecond) // a list of suggestions closes by itself
	}
	w.share.mu.Lock()
	if w.share.loan == l {
		l.timer = time.AfterFunc(menuHold, func() { w.giveBack(own) })
	}
	w.share.mu.Unlock()
}

// giveBack returns the front place and the mouse to the person, unless they
// already took them.
func (w *WindowsDriver) giveBack(own uintptr) {
	w.share.mu.Lock()
	l := w.share.loan
	w.share.loan = nil
	w.share.mu.Unlock()
	if l == nil || userElsewhere(own) {
		return
	}
	if windowExists(l.front) {
		activate(l.front)
	}
	sendMouseMove(l.cursor.X, l.cursor.Y)
}

// checkReach makes sure that the mouse would hit the agent's window at a point
// in it, and not something that lies on top.
func (w *WindowsDriver) checkReach(px, py int) error {
	own, _ := w.ownWindow()
	if own == 0 || !inOwnWindow(own, px, py) {
		return nil
	}
	h := windowAt(px, py)
	if h == 0 || isOwnWindow(h) || windowClass(h) == "ActiloSurface" {
		return nil // Actilo's own bar steps aside for the click
	}
	for _, f := range family(own) {
		if f == h {
			return nil
		}
	}
	return ErrCovered
}

// inOwnWindow reports whether a point is in the agent's window or one of its
// dialogs.
func inOwnWindow(own uintptr, px, py int) bool {
	for _, h := range family(own) {
		if b, ok := windowBounds(h); ok && image.Pt(px, py).In(b) {
			return true
		}
	}
	return false
}

// clickShared clicks on a shared desktop: through the app when the person works
// elsewhere and the control allows it, else with the mouse.
func (w *WindowsDriver) clickShared(ctx context.Context, px, py int, button string, count int) error {
	own, gone := w.ownWindow()
	if gone {
		return ErrWindowGone
	}
	if own != 0 && !responds(own) {
		return ErrNotResponding
	}
	if err := w.waitForTurn(ctx); err != nil {
		return err
	}
	before := appWindows()
	if own == 0 {
		// The first click chooses the window.
		if h := rootOwner(windowAt(px, py)); isAppWindow(h) {
			w.setOwnWindow(h)
			own = h
		}
	}
	away := userElsewhere(own)
	if away && !inOwnWindow(own, px, py) {
		return ErrOutsideWindow
	}
	front, _, _ := procGetForegroundWindow.Call()

	if away && (button == "" || button == "left") && count <= 1 {
		if el, ok := w.pressable(px, py); ok {
			target := lastPopup(own)
			// The app may come to the front for a moment. A key that is on its way
			// from the person must not land in it.
			_ = waitForQuiet(ctx, 250*time.Millisecond, 3*time.Second)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if postButtonClick(target, px, py) || (w.uia != nil && w.uia.press(ctx, target, el)) {
				w.presence.press(px, py)
				w.keepFront(own, front)
				w.followNewWindow(ctx, own, before, front)
				return nil
			}
		}
	}
	if own == 0 || (!away && !inOwnWindow(own, px, py)) {
		// The taskbar, the desktop or another window: what comes to the front
		// is the window the agent chose.
		if err := waitForPause(ctx, userPatience); err != nil {
			return err
		}
		if err := w.clickHere(ctx, px, py, button, count); err != nil {
			return err
		}
		if err := sleepCtx(ctx, 350*time.Millisecond); err != nil {
			return err
		}
		if now, _, _ := procGetForegroundWindow.Call(); isAppWindow(rootOwner(now)) {
			w.setOwnWindow(now)
		}
		return nil
	}
	if err := w.withFocus(ctx, func() error { return w.clickHere(ctx, px, py, button, count) }); err != nil {
		return err
	}
	if !away {
		front = 0
	}
	w.followNewWindow(ctx, own, before, front)
	return nil
}

// keepFront puts the person's window back when an app came to the front by
// itself while it was pressed from behind. Some do that.
func (w *WindowsDriver) keepFront(own, front uintptr) {
	for range 6 {
		if !userElsewhere(own) && windowExists(front) {
			activate(front)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// postButtonClick presses a Windows Forms button with a message to the button
// itself. Through UI Automation its window would come to the front. It reports
// false for every other kind of control.
func postButtonClick(window uintptr, px, py int) bool {
	at := winPoint{int32(px), int32(py)}
	child := window
	for range 12 {
		pt := at
		_, _, _ = procScreenToClient.Call(child, uintptr(unsafe.Pointer(&pt)))
		next, _, _ := procRealChildWindowFromPoint.Call(child, uintptr(uint32(pt.X))|uintptr(uint32(pt.Y))<<32)
		if next == 0 || next == child {
			break
		}
		child = next
	}
	if child == window || !strings.HasPrefix(windowClass(child), "WindowsForms10.BUTTON") {
		return false
	}
	const bmClick = 0x00F5
	ok, _, _ := procPostMessageW.Call(child, bmClick, 0, 0) // not sent: a dialog that opens would block
	return ok != 0
}

func appWindows() map[uintptr]bool {
	out := map[uintptr]bool{}
	for _, h := range topWindows() {
		if isAppWindow(h) {
			out[h] = true
		}
	}
	return out
}

// followNewWindow makes a window that a click opened the agent's, such as a
// link that opens in a new one. front goes back to the person when it is not 0.
func (w *WindowsDriver) followNewWindow(ctx context.Context, own uintptr, before map[uintptr]bool, front uintptr) {
	if sleepCtx(ctx, 220*time.Millisecond) != nil {
		return
	}
	for h := range appWindows() {
		if !before[h] && windowPID(h) == windowPID(own) {
			w.setOwnWindow(h)
			if now, _, _ := procGetForegroundWindow.Call(); front != 0 && rootOwner(now) == h && windowExists(front) {
				activate(front)
			}
			return
		}
	}
}

// pressable returns the control under a point that an app can press by itself.
func (w *WindowsDriver) pressable(px, py int) (Element, bool) {
	sw, sh := winScreenSize()
	w.share.mu.Lock()
	defer w.share.mu.Unlock()
	best, size := Element{}, math.MaxInt
	for _, el := range w.share.last {
		x, y := el.X*(sw-1)/1000, el.Y*(sh-1)/1000
		hw, hh := el.Width*sw/2000+2, el.Height*sh/2000+2
		if px < x-hw || px > x+hw || py < y-hh || py > y+hh {
			continue
		}
		if a := el.Width * el.Height; a < size {
			best, size = el, a
		}
	}
	switch best.Role {
	// Not a menu item: a menu closes when its window is not in front.
	case "Button", "SplitButton", "Hyperlink", "CheckBox", "RadioButton", "TabItem", "ListItem", "TreeItem":
		return best, true
	}
	return best, false // a field needs the caret, and that needs the focus
}

// captureShared returns the screen as the agent may see it: while the person
// uses another window, only the agent's window, at its place.
func (w *WindowsDriver) captureShared() (image.Image, error) {
	own, gone := w.ownWindow()
	if gone {
		return nil, ErrWindowGone
	}
	if own == 0 || !userElsewhere(own) {
		return captureScreen()
	}
	if !responds(own) {
		return nil, ErrNotResponding
	}
	w.unminimize(own)
	w.wake(own)
	if !userElsewhere(own) {
		// It is in front for a moment. Still show nothing of the person's.
		time.Sleep(30 * time.Millisecond)
	}
	sw, sh := winScreenSize()
	out := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.RGBA{38, 40, 44, 255}), image.Point{}, draw.Src)
	drawn := false
	for _, h := range family(own) {
		pic, at := printWindow(h)
		if pic == nil {
			continue
		}
		b, ok := windowBounds(h)
		if !ok {
			b = at
		}
		b = b.Intersect(at).Intersect(out.Bounds())
		draw.Draw(out, b, pic, b.Min.Sub(at.Min), draw.Src)
		drawn = drawn || h == own
	}
	if !drawn {
		return nil, errors.New("your window did not give a picture while another one is in front of it. Try again")
	}
	return out, nil
}

// unminimize brings the agent's window back behind the others, after the person
// put it away.
func (w *WindowsDriver) unminimize(own uintptr) {
	if ic, _, _ := procIsIconic.Call(own); ic == 0 {
		return
	}
	_, _, _ = procShowWindowFocus.Call(own, swShowNoActivate)
	_, _, _ = procSetWindowPos.Call(own, 1, 0, 0, 0, 0, 0x0013) // HWND_BOTTOM, no move, size or activation
	time.Sleep(250 * time.Millisecond)
}

// wakeHold is how long a window that was woken stays in front, so a picture
// and the list of its controls need it only once.
const wakeHold = 350 * time.Millisecond

// wake brings a window forward for a moment when it stopped drawing. Chrome,
// and apps built like it, do that as soon as another window covers them.
// Without a pause of the person, the picture stays the last one it drew.
func (w *WindowsDriver) wake(own uintptr) {
	w.share.mu.Lock()
	awake := w.share.browserPID != 0 && w.share.browserPID == windowPID(own)
	w.share.mu.Unlock()
	if awake || !strings.HasPrefix(windowClass(own), "Chrome_WidgetWin") || !covered(own) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if waitForPause(ctx, 4*time.Second) != nil || w.borrow(ctx, own) != nil {
		return
	}
	time.Sleep(220 * time.Millisecond) // time to draw and to list its controls
	w.share.mu.Lock()
	if l := w.share.loan; l != nil {
		l.timer = time.AfterFunc(wakeHold, func() { w.giveBack(own) })
	}
	w.share.mu.Unlock()
}

// covered reports whether nothing of a window can be seen.
func covered(own uintptr) bool {
	b, ok := windowBounds(own)
	sw, sh := winScreenSize()
	b = b.Intersect(image.Rect(0, 0, sw, sh))
	if !ok || b.Empty() {
		return true
	}
	const n = 12
	for i := range n {
		for j := range n {
			x, y := b.Min.X+(2*i+1)*b.Dx()/(2*n), b.Min.Y+(2*j+1)*b.Dy()/(2*n)
			if rootOwner(windowAt(x, y)) == own {
				return false
			}
		}
	}
	return true
}

// printWindow is askForPicture with an end. An app that freezes in the middle
// keeps only its own request waiting.
func printWindow(h uintptr) (*image.RGBA, image.Rectangle) {
	type answer struct {
		pic *image.RGBA
		at  image.Rectangle
	}
	ch := make(chan answer, 1)
	go func() {
		pic, at := askForPicture(h)
		ch <- answer{pic, at}
	}()
	select {
	case a := <-ch:
		return a.pic, a.at
	case <-time.After(4 * time.Second):
		return nil, image.Rectangle{}
	}
}

// askForPicture asks an app for the picture of its window, also when another
// window covers it. It returns nil when the app gives none.
func askForPicture(h uintptr) (*image.RGBA, image.Rectangle) {
	var rc winRect
	if ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&rc))); ok == 0 {
		return nil, image.Rectangle{}
	}
	at := image.Rect(int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom))
	if at.Empty() || at.Dx() > 16384 || at.Dy() > 16384 {
		return nil, at
	}
	dc, bmp, old, pix := newDIB(at.Dx(), at.Dy())
	if dc == 0 {
		return nil, at
	}
	defer freeDIB(dc, bmp, old)
	const renderFullContent = 2
	if ok, _, _ := procPrintWindow.Call(h, dc, renderFullContent); ok == 0 {
		return nil, at
	}
	_, _, _ = procGdiFlush.Call()
	out := image.NewRGBA(image.Rect(0, 0, at.Dx(), at.Dy()))
	blank := true
	for i := 0; i < len(pix); i += 4 {
		b, g, r := pix[i], pix[i+1], pix[i+2]
		if r|g|b != 0 {
			blank = false
		}
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = r, g, b, 255
	}
	if blank {
		return nil, at
	}
	return out, at
}

// adoptNewWindow runs open and makes the window that appears the agent's. The
// person keeps the front place when they were working elsewhere.
func (w *WindowsDriver) adoptNewWindow(ctx context.Context, open func() error) error {
	if !w.share.on.Load() {
		return open()
	}
	own, _ := w.ownWindow()
	away := own != 0 && userElsewhere(own)
	front, _, _ := procGetForegroundWindow.Call()
	before := appWindows()
	if err := open(); err != nil {
		return err
	}
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); {
		if err := sleepCtx(ctx, 80*time.Millisecond); err != nil {
			return err
		}
		found := uintptr(0)
		for _, h := range topWindows() {
			if !before[h] && isAppWindow(h) {
				found = h
				break
			}
		}
		if now, _, _ := procGetForegroundWindow.Call(); found == 0 && now != front && isAppWindow(rootOwner(now)) {
			found = rootOwner(now) // the app was open already and came to the front
		}
		if found == 0 {
			continue
		}
		w.setOwnWindow(found)
		_ = sleepCtx(ctx, 250*time.Millisecond)
		if away && windowExists(front) {
			activate(front)
		} else if userElsewhere(found) {
			activate(found)
		}
		return nil
	}
	return nil // an app without a window, or one that takes long
}
