//go:build windows

package driver

import (
	"image"
	"math"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procWindowFromPoint = focusUser32.NewProc("WindowFromPoint")
	procGetAncestor     = focusUser32.NewProc("GetAncestor")
	procIsZoomed        = focusUser32.NewProc("IsZoomed")
)

const (
	gaRoot                   = 2
	dwmwaExtendedFrameBounds = 9
)

// windowTracker knows which window the agent works in: the one its cursor goes
// to, or else the one in front.
type windowTracker struct {
	hwnd    uintptr
	front   uintptr
	aimed   time.Time // the movement that chose hwnd
	shownAt time.Time
}

// find returns the place of that window on the screen and the radius of its
// corners. It returns the whole screen for the desktop and the taskbar.
func (w *windowTracker) find(active bool, shownAt time.Time, aim *glide, screen image.Rectangle, scale float64) (image.Rectangle, float64) {
	if shownAt != w.shownAt {
		*w = windowTracker{shownAt: shownAt}
	}
	// Between two calls the user may look at another window. The frame stays
	// with the one the agent used.
	if active || w.front == 0 {
		if aim != nil && aim.start != w.aimed {
			w.aimed = aim.start
			w.hwnd = windowAt(int(aim.toX), int(aim.toY))
		}
		if front, _, _ := procGetForegroundWindow.Call(); front != 0 && front != w.front && !isOwnWindow(front) {
			w.front, w.hwnd = front, front
		}
	}
	bounds, ok := windowBounds(w.hwnd)
	bounds = bounds.Intersect(screen)
	if least := int(160 * scale); !ok || bounds.Dx() < least || bounds.Dy() < least {
		return screen, 0
	}
	if z, _, _ := procIsZoomed.Call(w.hwnd); z != 0 || bounds == screen {
		return bounds, 0
	}
	return bounds, 8 * scale
}

// windowAt returns the top-level window under a point. The layers of the
// presence let everything through, so they are never the answer.
func windowAt(x, y int) uintptr {
	h, _, _ := procWindowFromPoint.Call(uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32)
	if h == 0 {
		return 0
	}
	root, _, _ := procGetAncestor.Call(h, gaRoot)
	return root
}

// windowBounds returns the visible bounds of an app window, without its shadow.
func windowBounds(hwnd uintptr) (image.Rectangle, bool) {
	if hwnd == 0 {
		return image.Rectangle{}, false
	}
	if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
		return image.Rectangle{}, false
	}
	if ic, _, _ := procIsIconic.Call(hwnd); ic != 0 {
		return image.Rectangle{}, false
	}
	var name [64]uint16
	_, _, _ = procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	switch windows.UTF16ToString(name[:]) {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return image.Rectangle{}, false
	}
	var rc winRect
	if procDwmGetWindowAttribute.Find() == nil {
		if r, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&rc)), unsafe.Sizeof(rc)); r == 0 {
			return image.Rect(int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom)), true
		}
	}
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return image.Rect(int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom)), ok != 0
}

// frameScale makes the waves smaller in small windows.
func frameScale(win image.Rectangle, scale float64) float64 {
	least := float64(min(win.Dx(), win.Dy()))
	return scale * math.Max(0.5, math.Min(1, least/(640*scale)))
}
