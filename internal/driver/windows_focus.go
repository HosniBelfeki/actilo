//go:build windows

package driver

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Actilo's own windows (the pill, the Lens layer) must never receive the
// agent's input. They are invisible to the model, so a click aimed at the
// browser's address bar could land on the pill, and keys typed right after
// you used the pill would go into it.

var (
	focusUser32                  = windows.NewLazySystemDLL("user32.dll")
	procGetWindowThreadProcessID = focusUser32.NewProc("GetWindowThreadProcessId")
	procGetTopWindow             = focusUser32.NewProc("GetTopWindow")
	procGetWindowNext            = focusUser32.NewProc("GetWindow")
	procIsIconic                 = focusUser32.NewProc("IsIconic")
	procGetWindowTextLengthW     = focusUser32.NewProc("GetWindowTextLengthW")
	procFindWindowW              = focusUser32.NewProc("FindWindowW")
	procShowWindowFocus          = focusUser32.NewProc("ShowWindow")
	procDwmGetWindowAttribute    = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
)

const (
	gwHwndNext       = 2
	gwlExStyle       = ^uintptr(19) // -20
	wsExToolWindowF  = 0x00000080
	swHideF          = 0
	swShowNoActivate = 4
	dwmwaCloaked     = 14
)

var selfPID = uint32(os.Getpid())

func windowPID(hwnd uintptr) uint32 {
	var pid uint32
	_, _, _ = procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

// isOwnWindow reports whether hwnd belongs to this Actilo process.
func isOwnWindow(hwnd uintptr) bool { return hwnd != 0 && windowPID(hwnd) == selfPID }

// topForeignWindow returns the highest normal app window (visible, not
// minimized, titled, not a tool window, not cloaked) that is not Actilo's.
func topForeignWindow() uintptr {
	h, _, _ := procGetTopWindow.Call(0)
	for i := 0; h != 0 && i < 2000; i++ {
		if isCandidate(h) {
			return h
		}
		h, _, _ = procGetWindowNext.Call(h, gwHwndNext)
	}
	return 0
}

func isCandidate(h uintptr) bool {
	if isOwnWindow(h) {
		return false
	}
	if v, _, _ := procIsWindowVisible.Call(h); v == 0 {
		return false
	}
	if ic, _, _ := procIsIconic.Call(h); ic != 0 {
		return false
	}
	if n, _, _ := procGetWindowTextLengthW.Call(h); n == 0 {
		return false
	}
	if ex, _, _ := procGetWindowLongPtrW.Call(h, gwlExStyle); ex&wsExToolWindowF != 0 {
		return false
	}
	var cloaked uint32
	if procDwmGetWindowAttribute.Find() == nil {
		_, _, _ = procDwmGetWindowAttribute.Call(h, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
	}
	return cloaked == 0
}

// ensureForeignFocus gives keyboard focus back to the user's app when a
// Actilo window has it, so typed text and shortcuts reach the right place.
func ensureForeignFocus() {
	fg, _, _ := procGetForegroundWindow.Call()
	if !isOwnWindow(fg) {
		return
	}
	if target := topForeignWindow(); target != 0 {
		_, _, _ = procSetForegroundWindow.Call(target)
		time.Sleep(60 * time.Millisecond)
	}
}

// pillAt returns the Actilo pill window if it is visible and covers (px, py).
func pillAt(px, py int) uintptr {
	cls, _ := windows.UTF16PtrFromString("ActiloSurface")
	title, _ := windows.UTF16PtrFromString("Actilo pill")
	h, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)))
	if h == 0 {
		return 0
	}
	if v, _, _ := procIsWindowVisible.Call(h); v == 0 {
		return 0
	}
	var rc winRect
	if ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&rc))); ok == 0 {
		return 0
	}
	if px >= int(rc.Left) && px < int(rc.Right) && py >= int(rc.Top) && py < int(rc.Bottom) {
		return h
	}
	return 0
}

// withPointClear hides the pill while fn clicks at (px, py) underneath it.
func withPointClear(px, py int, fn func() error) error {
	h := pillAt(px, py)
	if h == 0 {
		return fn()
	}
	_, _, _ = procShowWindowFocus.Call(h, swHideF)
	time.Sleep(40 * time.Millisecond)
	err := fn()
	time.AfterFunc(250*time.Millisecond, func() { _, _, _ = procShowWindowFocus.Call(h, swShowNoActivate) })
	return err
}
