//go:build windows

package driver

import (
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	procGetDC                         = user32.NewProc("GetDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	procGetWindowTextW                = user32.NewProc("GetWindowTextW")
	procEnumWindows                   = user32.NewProc("EnumWindows")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procGetWindowRect                 = user32.NewProc("GetWindowRect")
	procGetWindowLongPtrW             = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW             = user32.NewProc("SetWindowLongPtrW")
	procSetWindowRgn                  = user32.NewProc("SetWindowRgn")
	procIsWindowVisible               = user32.NewProc("IsWindowVisible")
	procCreateRoundRectRgn            = gdi32.NewProc("CreateRoundRectRgn")
	procRegisterHotKey                = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey              = user32.NewProc("UnregisterHotKey")
	procDwmSetWindowAttribute         = dwmapi.NewProc("DwmSetWindowAttribute")
	procGetCursorPos                  = user32.NewProc("GetCursorPos")
	procSendInput                     = user32.NewProc("SendInput")
	procGetAsyncKeyState              = user32.NewProc("GetAsyncKeyState")
	procCreateCompatibleDC            = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC                      = gdi32.NewProc("DeleteDC")
	procCreateCompatibleBitmap        = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject                  = gdi32.NewProc("SelectObject")
	procDeleteObject                  = gdi32.NewProc("DeleteObject")
	procBitBlt                        = gdi32.NewProc("BitBlt")
	procGetDIBits                     = gdi32.NewProc("GetDIBits")
	procShellExecuteW                 = shell32.NewProc("ShellExecuteW")
)

const (
	smCxScreen = 0
	smCyScreen = 1
	srccopy    = 0x00CC0020

	inputMouse    = 0
	inputKeyboard = 1

	mouseEventMove       = 0x0001
	mouseEventLeftDown   = 0x0002
	mouseEventLeftUp     = 0x0004
	mouseEventRightDown  = 0x0008
	mouseEventRightUp    = 0x0010
	mouseEventMiddleDown = 0x0020
	mouseEventMiddleUp   = 0x0040
	mouseEventWheel      = 0x0800
	mouseEventHWheel     = 0x1000
	mouseEventAbsolute   = 0x8000

	keyEventExtended = 0x0001
	keyEventKeyUp    = 0x0002
	keyEventUnicode  = 0x0004

	vkEscape = 0x1B
)

type winPoint struct {
	X int32
	Y int32
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type keybdInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

// winInput matches sizeof(INPUT) == 40 bytes on amd64 Windows.
type winInput struct {
	Type uint32
	_    uint32
	Mi   mouseInput
}

// winKbdInput matches sizeof(INPUT) == 40 bytes on amd64 Windows.
type winKbdInput struct {
	Type uint32
	_    uint32
	Ki   keybdInput
	_    [8]byte
}

// WindowsDriver controls the native Windows desktop using pure Win32 syscalls
// (zero CGO dependencies) plus a native transparent click-through overlay.
type WindowsDriver struct {
	mu       sync.RWMutex
	overlays []OverlayShape
	heldKeys map[uint16]bool
	overlay  *windowsOverlay
	presence *windowsPresence
	uia      *uiaBridge
	share    sharing
	ownEsc   atomic.Int64 // when Actilo itself last pressed Esc, in Unix ms
}

// NewWindowsDriver initializes per-monitor DPI awareness and returns a native WindowsDriver.
func NewWindowsDriver() *WindowsDriver {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	if procSetProcessDpiAwarenessContext.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessContext.Call(^uintptr(3))
	} else if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}

	d := &WindowsDriver{
		heldKeys: make(map[uint16]bool),
		uia:      newUIABridge(),
		presence: newWindowsPresence(),
	}
	d.overlay = newWindowsOverlay()
	return d
}

// StartOverlay launches the native click-through transparent desktop overlay
// (excluded from BitBlt capture via WDA_EXCLUDEFROMCAPTURE).
func (w *WindowsDriver) StartOverlay(ctx context.Context) {
	if w.overlay != nil {
		go w.overlay.Run(ctx)
	}
}

// PinFloatingWindow locates a window whose title contains titleSub (e.g. "Actilo Pilot"),
// sets it HWND_TOPMOST so it stays floating above all apps, and excludes it from
// BitBlt screen capture so the AI model never sees or clicks the pill itself.
func (w *WindowsDriver) PinFloatingWindow(ctx context.Context, titleSub string) {
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		buf := make([]uint16, 256)
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 {
			title := syscall.UTF16ToString(buf[:n])
			if strings.Contains(title, titleSub) {
				makeFramelessRoundedTopMost(hwnd)
				return 0 // stop enumeration
			}
		}
		return 1
	})

	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		ret, _, _ := procEnumWindows.Call(cb, 0)
		if ret == 0 {
			// Re-apply once more briefly in case browser finishes init
			time.Sleep(500 * time.Millisecond)
			procEnumWindows.Call(cb, 0)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// FocusWindow brings any window matching titleSub to the foreground.
func (w *WindowsDriver) FocusWindow(titleSub string) {
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		buf := make([]uint16, 256)
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 && strings.Contains(syscall.UTF16ToString(buf[:n]), titleSub) {
			procSetForegroundWindow.Call(hwnd)
			return 0
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
}

// WatchHotkey listens globally for Ctrl+Shift+Space and invokes onTrigger.
func (w *WindowsDriver) WatchHotkey(ctx context.Context, onTrigger func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const (
		modControl = 0x0002
		modShift   = 0x0004
		modNoRep   = 0x4000
		vkSpace    = 0x20
		wmHotKey   = 0x0312
	)
	ok, _, _ := procRegisterHotKey.Call(0, 1, modControl|modShift|modNoRep, vkSpace)
	if ok == 0 {
		return
	}
	defer procUnregisterHotKey.Call(0, 1)

	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	var msg winMsg
	for {
		for {
			has, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
			if has == 0 {
				break
			}
			if msg.Message == wmHotKey && onTrigger != nil {
				w.FocusWindow("Actilo Pilot")
				onTrigger()
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ownEscWindow covers the time between two looks at the keyboard.
const ownEscWindow = 150 * time.Millisecond

// WatchDoubleEsc invokes onStop whenever the user taps Escape twice anywhere in Windows.
func (w *WindowsDriver) WatchDoubleEsc(ctx context.Context, onStop func()) {
	ticker := time.NewTicker(45 * time.Millisecond)
	defer ticker.Stop()

	wasDown := false
	var lastTap time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state, _, _ := procGetAsyncKeyState.Call(uintptr(vkEscape))
			isDown := (state & 0x8000) != 0
			// Esc pressed by the agent is not the user asking to stop.
			own := time.Since(time.UnixMilli(w.ownEsc.Load())) < ownEscWindow
			if isDown && !wasDown && !own {
				now := time.Now()
				if !lastTap.IsZero() && now.Sub(lastTap) < 650*time.Millisecond {
					lastTap = time.Time{}
					if onStop != nil {
						onStop()
					}
				} else {
					lastTap = now
				}
			}
			wasDown = isDown
		}
	}
}

// Capabilities reports WindowsDriver features.
func (w *WindowsDriver) Capabilities() Capabilities {
	return Capabilities{
		Name:          "windows-win32",
		Accessibility: true,
		NativeOverlay: true,
		MouseTakeover: !w.share.on.Load(),
	}
}

// Capture returns a picture of the primary monitor. On a shared desktop it
// shows only the agent's window while the person uses another one.
func (w *WindowsDriver) Capture(_ context.Context) (image.Image, error) {
	if w.share.on.Load() {
		return w.captureShared()
	}
	return captureScreen()
}

// captureScreen grabs the primary monitor via BitBlt into an RGBA image.
func captureScreen() (image.Image, error) {
	sw, sh := winScreenSize()
	if sw <= 0 || sh <= 0 {
		return nil, fmt.Errorf("invalid screen dimensions %dx%d", sw, sh)
	}

	hdcScreen, _, err := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, fmt.Errorf("GetDC failed: %v", err)
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(hdcMem)

	hBitmap, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(sw), uintptr(sh))
	if hBitmap == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	defer procSelectObject.Call(hdcMem, oldObj)

	ok, _, err := procBitBlt.Call(hdcMem, 0, 0, uintptr(sw), uintptr(sh), hdcScreen, 0, 0, srccopy)
	if ok == 0 {
		return nil, fmt.Errorf("BitBlt failed: %v", err)
	}

	bi := bitmapInfo{
		BmiHeader: bitmapInfoHeader{
			BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			BiWidth:       int32(sw),
			BiHeight:      -int32(sh), // Top-down DIB
			BiPlanes:      1,
			BiBitCount:    32,
			BiCompression: 0, // BI_RGB
		},
	}

	buf := make([]byte, sw*sh*4)
	lines, _, err := procGetDIBits.Call(
		hdcMem,
		hBitmap,
		0,
		uintptr(sh),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)),
		0,
	)
	if lines == 0 {
		return nil, fmt.Errorf("GetDIBits failed: %v", err)
	}

	// Convert BGRA (Windows DIB) -> RGBA (Go image.RGBA) in-place
	for i := 0; i < len(buf); i += 4 {
		buf[i], buf[i+2] = buf[i+2], buf[i]
		buf[i+3] = 255
	}

	return &image.RGBA{
		Pix:    buf,
		Stride: sw * 4,
		Rect:   image.Rect(0, 0, sw, sh),
	}, nil
}

// Context returns the foreground window title, screen resolution, and cursor coordinates.
func (w *WindowsDriver) Context(ctx context.Context) (DesktopContext, error) {
	sw, sh := winScreenSize()
	cur, _ := w.CursorPosition(ctx)

	title := ""
	hwnd, _, _ := procGetForegroundWindow.Call()
	if own, _ := w.ownWindow(); own != 0 {
		hwnd = lastPopup(own)
	}
	if hwnd != 0 {
		buf := make([]uint16, 256)
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 {
			title = syscall.UTF16ToString(buf[:n])
		}
	}

	return DesktopContext{
		ActiveWindow: title,
		ScreenWidth:  sw,
		ScreenHeight: sh,
		CursorX:      cur.X,
		CursorY:      cur.Y,
		DriverName:   "windows-win32",
	}, nil
}

// Elements extracts interactive controls from the foreground Windows app via UI Automation,
// automatically redacting password fields.
func (w *WindowsDriver) Elements(ctx context.Context, redactPasswords bool) ([]Element, error) {
	if w.uia == nil {
		return nil, nil
	}
	own, gone := w.ownWindow()
	if gone {
		return nil, ErrWindowGone
	}
	var in []uintptr
	if own != 0 && !responds(own) {
		return nil, ErrControlsUnread
	}
	if own != 0 {
		if userElsewhere(own) {
			w.unminimize(own)
			w.wake(own)
		}
		in = controlWindows(own)
	}
	elems, err := w.uia.ElementsOf(ctx, in, redactPasswords)
	if w.share.on.Load() {
		w.share.mu.Lock()
		w.share.last = elems
		w.share.mu.Unlock()
	}
	return elems, err
}

// MoveWindowByDelta moves a matching window by (dx, dy) pixels (used for borderless pill dragging).
func (w *WindowsDriver) MoveWindowByDelta(titleSub string, dx, dy int) {
	hwnd := findWindowByTitle(titleSub)
	if hwnd == 0 {
		return
	}
	var rc winRect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	if ok == 0 {
		return
	}
	// SWP_NOSIZE | SWP_NOZORDER | SWP_NOACTIVATE = 0x0015
	procSetWindowPos.Call(hwnd, 0, uintptr(int(rc.Left)+dx), uintptr(int(rc.Top)+dy), 0, 0, 0x0015)
}

// MinimizeWindow minimizes a matching floating window.
func (w *WindowsDriver) MinimizeWindow(titleSub string) {
	if hwnd := findWindowByTitle(titleSub); hwnd != 0 {
		procShowWindow.Call(hwnd, 6) // SW_MINIMIZE
	}
}

func findWindowByTitle(titleSub string) uintptr {
	var found uintptr
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		buf := make([]uint16, 256)
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 && strings.Contains(syscall.UTF16ToString(buf[:n]), titleSub) {
			found = hwnd
			return 0
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return found
}

func makeFramelessRoundedTopMost(hwnd uintptr) {
	const (
		gwlStyle     = ^uintptr(15) // -16
		wsCaption    = 0x00C00000
		wsThickFrame = 0x00040000
		wsMinBox     = 0x00020000
		wsMaxBox     = 0x00010000
	)
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlStyle)
	newStyle := style &^ (wsCaption | wsThickFrame | wsMinBox | wsMaxBox)
	procSetWindowLongPtrW.Call(hwnd, gwlStyle, newStyle)

	// Center horizontally near top of primary screen with compact pill geometry
	sw, _ := winScreenSize()
	w, h := 780, 128
	x := max2(16, (sw-w)/2)
	y := 14
	// HWND_TOPMOST = -1; SWP_FRAMECHANGED | SWP_NOACTIVATE = 0x0030
	procSetWindowPos.Call(hwnd, ^uintptr(0), uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0x0030)
	if os.Getenv("ACTILO_SHOW_UI_IN_CAPTURE") != "1" {
		procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeFromCapture)
	}

	rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), 28, 28)
	if rgn != 0 {
		procSetWindowRgn.Call(hwnd, rgn, 1)
	}
	if procDwmSetWindowAttribute.Find() == nil {
		round := uint32(2)
		procDwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&round)), 4)
	}
}

// MoveMouse moves the real Windows cursor smoothly or instantaneously.
func (w *WindowsDriver) MoveMouse(ctx context.Context, px, py int, speed string) error {
	w.presence.follow(px, py)
	if speed == "deliberate" || speed == "balanced" {
		cur, err := w.CursorPosition(ctx)
		if err == nil {
			steps := 8
			if speed == "deliberate" {
				steps = 16
			}
			for i := 1; i <= steps; i++ {
				ix := cur.X + (px-cur.X)*i/steps
				iy := cur.Y + (py-cur.Y)*i/steps
				sendMouseMove(ix, iy)
				time.Sleep(10 * time.Millisecond)
			}
			if w.overlay != nil {
				w.overlay.SetCursor(px, py)
			}
			return nil
		}
	}
	sendMouseMove(px, py)
	if w.overlay != nil {
		w.overlay.SetCursor(px, py)
	}
	return nil
}

// Click moves to (px, py) and sends real mouse clicks.
func (w *WindowsDriver) Click(ctx context.Context, px, py int, button string, count int) error {
	if count <= 0 {
		count = 1
	}
	if w.share.on.Load() {
		return w.clickShared(ctx, px, py, button, count)
	}
	return w.clickHere(ctx, px, py, button, count)
}

func (w *WindowsDriver) clickHere(ctx context.Context, px, py int, button string, count int) error {
	if err := w.checkReach(px, py); err != nil {
		return err
	}
	if err := w.GlideTo(ctx, px, py); err != nil {
		return err
	}
	if err := w.MoveMouse(ctx, px, py, "fast"); err != nil {
		return err
	}
	downFlag, upFlag := winMouseFlags(button)
	return withPointClear(px, py, func() error {
		w.presence.click()
		for i := 0; i < count; i++ {
			sendMouseButton(downFlag)
			time.Sleep(25 * time.Millisecond)
			sendMouseButton(upFlag)
			if i+1 < count {
				time.Sleep(45 * time.Millisecond)
			}
		}
		return nil
	})
}

// Drag drags from (x1, y1) to (x2, y2).
func (w *WindowsDriver) Drag(ctx context.Context, x1, y1, x2, y2 int, button string) error {
	if own, _ := w.ownWindow(); own != 0 && userElsewhere(own) && !inOwnWindow(own, x1, y1) {
		return ErrOutsideWindow
	}
	return w.withFocus(ctx, func() error { return w.dragHere(ctx, x1, y1, x2, y2, button) })
}

func (w *WindowsDriver) dragHere(ctx context.Context, x1, y1, x2, y2 int, button string) error {
	downFlag, upFlag := winMouseFlags(button)
	if err := w.checkReach(x1, y1); err != nil {
		return err
	}
	if err := w.GlideTo(ctx, x1, y1); err != nil {
		return err
	}
	if err := w.MoveMouse(ctx, x1, y1, "fast"); err != nil {
		return err
	}
	return withPointClear(x1, y1, func() error {
		w.presence.click()
		sendMouseButton(downFlag)
		defer sendMouseButton(upFlag)
		return w.MoveMouse(ctx, x2, y2, "balanced")
	})
}

// dragPath drags through all the points without letting go.
func (w *WindowsDriver) dragPath(ctx context.Context, path []Point, button string) error {
	own, _ := w.ownWindow()
	for _, p := range path {
		if own != 0 && userElsewhere(own) && !inOwnWindow(own, p.X, p.Y) {
			return ErrOutsideWindow
		}
	}
	return w.withFocus(ctx, func() error {
		start := path[0]
		if err := w.checkReach(start.X, start.Y); err != nil {
			return err
		}
		if err := w.GlideTo(ctx, start.X, start.Y); err != nil {
			return err
		}
		if err := w.MoveMouse(ctx, start.X, start.Y, "fast"); err != nil {
			return err
		}
		down, up := winMouseFlags(button)
		return withPointClear(start.X, start.Y, func() error {
			w.presence.click()
			sendMouseButton(down)
			defer sendMouseButton(up)
			at := start
			for _, p := range path[1:] {
				// Short steps, because apps join them with straight lines.
				steps := max(1, int(math.Hypot(float64(p.X-at.X), float64(p.Y-at.Y))/12))
				for i := 1; i <= steps; i++ {
					sendMouseMove(at.X+(p.X-at.X)*i/steps, at.Y+(p.Y-at.Y)*i/steps)
					if err := sleepCtx(ctx, 3*time.Millisecond); err != nil {
						return err
					}
				}
				at = p
				w.presence.follow(p.X, p.Y)
			}
			return sleepCtx(ctx, 20*time.Millisecond)
		})
	})
}

// Scroll scrolls at (px, py).
func (w *WindowsDriver) Scroll(ctx context.Context, px, py int, direction string, count int) error {
	if own, _ := w.ownWindow(); own == 0 && w.share.on.Load() && (px > 0 || py > 0) {
		if h := rootOwner(windowAt(px, py)); isAppWindow(h) {
			w.setOwnWindow(h)
		}
	} else if own != 0 {
		if b, ok := windowBounds(lastPopup(own)); ok && px <= 0 && py <= 0 {
			px, py = (b.Min.X+b.Max.X)/2, (b.Min.Y+b.Max.Y)/2 // not wherever the person left the mouse
		} else if userElsewhere(own) && !inOwnWindow(own, px, py) {
			return ErrOutsideWindow
		}
	}
	return w.withFocus(ctx, func() error { return w.scrollHere(ctx, px, py, direction, count) })
}

func (w *WindowsDriver) scrollHere(ctx context.Context, px, py int, direction string, count int) error {
	if count <= 0 {
		count = 3
	}
	if px > 0 || py > 0 {
		if err := w.checkReach(px, py); err != nil {
			return err
		}
		if err := w.GlideTo(ctx, px, py); err != nil {
			return err
		}
		_ = w.MoveMouse(ctx, px, py, "fast")
	}
	flag := uint32(mouseEventWheel)
	delta := int32(-120 * count) // WHEEL_DELTA = 120
	switch direction {
	case "up":
		delta = int32(120 * count)
	case "left":
		flag = mouseEventHWheel
		delta = int32(-120 * count)
	case "right":
		flag = mouseEventHWheel
		delta = int32(120 * count)
	}
	in := mouseInputStruct(0, 0, uint32(delta), flag)
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	noteOwnInput()
	return nil
}

// PressKey sends a key or key chord (e.g., "ctrl+l", "win+r", "Return", "alt+Tab").
// A repeated press stops when ctx is cancelled.
func (w *WindowsDriver) PressKey(ctx context.Context, chord string, count int) error {
	if count <= 0 {
		count = 1
	}
	vks, err := parseWinChord(chord)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return w.withFocus(ctx, func() error { return w.pressHere(ctx, vks, count) })
}

func (w *WindowsDriver) pressHere(ctx context.Context, vks []uint16, count int) error {
	ensureForeignFocus()
	return pressRepeatedly(ctx, count, 25*time.Millisecond, 40*time.Millisecond,
		func() {
			for _, vk := range vks {
				if vk == vkEscape {
					w.ownEsc.Store(time.Now().UnixMilli())
				}
				sendVK(vk, false)
			}
		},
		func() {
			for i := len(vks) - 1; i >= 0; i-- {
				sendVK(vks[i], true)
			}
		})
}

// HoldKey presses a key down until ReleaseKeys is called.
func (w *WindowsDriver) HoldKey(ctx context.Context, key string) error {
	vks, err := parseWinChord(key)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ensureForeignFocus()
	w.mu.Lock()
	defer w.mu.Unlock()
	// Stop cancels ctx, then releases the held keys under this lock. Checking
	// again here means a key can never go down after that release.
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, vk := range vks {
		w.heldKeys[vk] = true
		sendVK(vk, false)
	}
	return nil
}

// ReleaseKeys releases a specific key or all held keys.
func (w *WindowsDriver) ReleaseKeys(_ context.Context, key string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if strings.TrimSpace(key) == "" {
		for vk := range w.heldKeys {
			sendVK(vk, true)
		}
		w.heldKeys = make(map[uint16]bool)
		return nil
	}
	vks, err := parseWinChord(key)
	if err != nil {
		return err
	}
	for _, vk := range vks {
		delete(w.heldKeys, vk)
		sendVK(vk, true)
	}
	return nil
}

// OpenApp opens a Windows application or executable via ShellExecuteW.
func (w *WindowsDriver) OpenApp(ctx context.Context, target string) error {
	return w.adoptNewWindow(ctx, func() error { return openWindowsApp(ctx, target) })
}

// OpenURL opens a URL in the default Windows browser via ShellExecuteW.
func (w *WindowsDriver) OpenURL(ctx context.Context, rawURL string) error {
	if !w.share.on.Load() {
		return shellExecute("open", rawURL)
	}
	return w.openURLShared(ctx, rawURL)
}

// CursorPosition returns the current physical mouse coordinate.
func (w *WindowsDriver) CursorPosition(_ context.Context) (Point, error) {
	var pt winPoint
	ok, _, err := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if ok == 0 {
		return Point{}, fmt.Errorf("GetCursorPos failed: %v", err)
	}
	return Point{X: int(pt.X), Y: int(pt.Y)}, nil
}

// AddOverlay renders an annotation on the native click-through transparent desktop overlay.
func (w *WindowsDriver) AddOverlay(_ context.Context, shape OverlayShape) error {
	w.mu.Lock()
	shape.CreatedAt = time.Now()
	if shape.ID != "" {
		filtered := w.overlays[:0]
		for _, o := range w.overlays {
			if o.ID != shape.ID {
				filtered = append(filtered, o)
			}
		}
		w.overlays = filtered
	}
	w.overlays = append(w.overlays, shape)
	snapshot := append([]OverlayShape(nil), w.overlays...)
	w.mu.Unlock()

	if w.overlay != nil {
		w.overlay.SetShapes(snapshot)
	}
	return nil
}

// ClearOverlays clears one or all desktop overlay annotations.
func (w *WindowsDriver) ClearOverlays(_ context.Context, id string) error {
	w.mu.Lock()
	if strings.TrimSpace(id) == "" {
		w.overlays = nil
	} else {
		filtered := w.overlays[:0]
		for _, o := range w.overlays {
			if o.ID != id {
				filtered = append(filtered, o)
			}
		}
		w.overlays = filtered
	}
	snapshot := append([]OverlayShape(nil), w.overlays...)
	w.mu.Unlock()

	if w.overlay != nil {
		w.overlay.SetShapes(snapshot)
	}
	return nil
}

// Overlays returns active desktop overlay annotations.
func (w *WindowsDriver) Overlays() []OverlayShape {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]OverlayShape, len(w.overlays))
	copy(out, w.overlays)
	return out
}

// SetStatusBanner updates the native transparent desktop caption & amber safety border.
func (w *WindowsDriver) SetStatusBanner(text string, amberBorder bool) {
	if w.overlay != nil {
		w.overlay.SetBanner(text, amberBorder)
	}
}

// UseWebUI hands the Lens, the approval banner and the annotations to the
// web desktop UI (internal/desktop, lens.html); the native layer then stays
// empty and only draws when the web UI is not running.
func (w *WindowsDriver) UseWebUI(on bool) {
	if w.overlay != nil {
		w.overlay.SetWebUI(on)
	}
}

// SetCompanion updates the Actilo Lens drawn on the native overlay.
func (w *WindowsDriver) SetCompanion(state, caption string) {
	if w.overlay != nil {
		w.overlay.SetCompanion(state, caption)
	}
	if caption != "" {
		w.presence.caption(caption)
	}
}

func winScreenSize() (int, int) {
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	return int(sw), int(sh)
}

func sendMouseMove(px, py int) {
	sw, sh := winScreenSize()
	if sw <= 1 || sh <= 1 {
		return
	}
	nx := int32((int64(px) * 65535) / int64(sw-1))
	ny := int32((int64(py) * 65535) / int64(sh-1))
	in := mouseInputStruct(nx, ny, 0, mouseEventMove|mouseEventAbsolute)
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	noteOwnInput()
}

func sendMouseButton(flags uint32) {
	in := mouseInputStruct(0, 0, 0, flags)
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	noteOwnInput()
}

func mouseInputStruct(dx, dy int32, data, flags uint32) winInput {
	return winInput{
		Type: inputMouse,
		Mi: mouseInput{
			Dx:        dx,
			Dy:        dy,
			MouseData: data,
			DwFlags:   flags,
		},
	}
}

func winMouseFlags(button string) (uint32, uint32) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "right":
		return mouseEventRightDown, mouseEventRightUp
	case "middle":
		return mouseEventMiddleDown, mouseEventMiddleUp
	default:
		return mouseEventLeftDown, mouseEventLeftUp
	}
}

// extendedKey reports whether a key is not on the number pad. Without this
// mark Windows takes Home or an arrow for the one there, and drops the Shift
// that should select text.
func extendedKey(vk uint16) bool {
	return vk >= 0x21 && vk <= 0x28 || vk == 0x2D || vk == 0x2E || vk == 0x5B
}

func sendVK(vk uint16, up bool) {
	var flags uint32
	if extendedKey(vk) {
		flags = keyEventExtended
	}
	if up {
		flags |= keyEventKeyUp
	}
	in := winKbdInput{
		Type: inputKeyboard,
		Ki:   keybdInput{WVk: vk, DwFlags: flags},
	}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	noteOwnInput()
}

func shellExecute(verb, target string) error {
	vPtr, _ := syscall.UTF16PtrFromString(verb)
	tPtr, _ := syscall.UTF16PtrFromString(target)
	ret, _, err := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(vPtr)),
		uintptr(unsafe.Pointer(tPtr)),
		0,
		0,
		1, // SW_SHOWNORMAL
	)
	if ret <= 32 {
		return fmt.Errorf("ShellExecuteW(%q) failed (code=%d): %v", target, ret, err)
	}
	return nil
}

func parseWinChord(chord string) ([]uint16, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(chord)), "+")
	vks := make([]uint16, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		vk, ok := lookupVK(p)
		if !ok {
			return nil, fmt.Errorf("unsupported key %q in chord %q", p, chord)
		}
		vks = append(vks, vk)
	}
	if len(vks) == 0 {
		return nil, fmt.Errorf("empty key chord")
	}
	return vks, nil
}

func lookupVK(k string) (uint16, bool) {
	if len(k) == 1 {
		c := k[0]
		if c >= 'a' && c <= 'z' {
			return uint16(c - 'a' + 'A'), true
		}
		if c >= '0' && c <= '9' {
			return uint16(c), true
		}
	}
	table := map[string]uint16{
		"ctrl": 0x11, "control": 0x11,
		"cmd": 0x11, // Map cross-platform cmd+ shortcuts to Ctrl on Windows
		"alt": 0x12, "option": 0x12,
		"shift": 0x10,
		"win":   0x5B, "super": 0x5B, "meta": 0x5B,
		"enter": 0x0D, "return": 0x0D,
		"esc": 0x1B, "escape": 0x1B,
		"tab": 0x09, "space": 0x20,
		"backspace": 0x08, "delete": 0x2E, "del": 0x2E,
		"up": 0x26, "down": 0x28, "left": 0x25, "right": 0x27,
		"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
		"f1": 0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73, "f5": 0x74, "f6": 0x75,
		"f7": 0x76, "f8": 0x77, "f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B,
	}
	vk, ok := table[k]
	return vk, ok
}
