//go:build windows

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"

	"github.com/HosniBelfeki/actilo/internal/catalog"
	"github.com/HosniBelfeki/actilo/internal/update"
	"golang.org/x/sys/windows/registry"
)

var (
	user32                         = windows.NewLazySystemDLL("user32.dll")
	dwmapi                         = windows.NewLazySystemDLL("dwmapi.dll")
	ole32                          = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx             = ole32.NewProc("CoInitializeEx")
	procCoUninitialize             = ole32.NewProc("CoUninitialize")
	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procSetWindowPos               = user32.NewProc("SetWindowPos")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procPostMessageW               = user32.NewProc("PostMessageW")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procSetWindowDisplayAffinity   = user32.NewProc("SetWindowDisplayAffinity")
	procGetSystemMetrics           = user32.NewProc("GetSystemMetrics")
	procReleaseCapture             = user32.NewProc("ReleaseCapture")
	procSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	procSetWindowCompositionAttr   = user32.NewProc("SetWindowCompositionAttribute")
	procGetDpiForSystem            = user32.NewProc("GetDpiForSystem")
	procSetProcessDpiAwarenessCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	procLoadCursorW                = user32.NewProc("LoadCursorW")
	procDwmSetWindowAttribute      = dwmapi.NewProc("DwmSetWindowAttribute")
	gdi32                          = windows.NewLazySystemDLL("gdi32.dll")
	procCreateRoundRectRgn         = gdi32.NewProc("CreateRoundRectRgn")
	procSetWindowRgn               = user32.NewProc("SetWindowRgn")
	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	procGetTopWindow               = user32.NewProc("GetTopWindow")
	procGetWindow                  = user32.NewProc("GetWindow")
	procIsWindowVisible            = user32.NewProc("IsWindowVisible")
	procIsIconic                   = user32.NewProc("IsIconic")
	procGetWindowTextLengthW       = user32.NewProc("GetWindowTextLengthW")
	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
)

const (
	wsPopup                 = 0x80000000
	wsExTopmost             = 0x00000008
	wsExToolWindow          = 0x00000080
	wsExTransparent         = 0x00000020
	wsExLayered             = 0x00080000
	wsExNoActivate          = 0x08000000
	wsExNoRedirectionBmp    = 0x00200000
	swShowNoActivate        = 4
	swpNoZOrder             = 0x0004
	swpNoActivate           = 0x0010
	hwndTopmost             = ^uintptr(0) // (HWND)-1
	wmDestroy               = 0x0002
	wmMove                  = 0x0003
	wmSize                  = 0x0005
	wmClose                 = 0x0010
	wmNcHitTest             = 0x0084
	wmNcLButtonDown         = 0x00A1
	wmMouseActivate         = 0x0021
	htCaption               = 2
	htTransparent           = ^uintptr(0) // -1
	maNoActivate            = 3
	lwaAlpha                = 0x2
	wdaExcludeFromCapture   = 0x11
	smCxScreen              = 0
	smCyScreen              = 1
	wcaAccentPolicy         = 19
	accentAcrylicBlur       = 4
	dwmwaCornerPreference   = 33
	dwmwcpDoNotRound        = 1
	dwmwaUseDarkMode        = 20
	idcArrow                = 32512
	pillWidthDIP            = 640
	pillHeightDIP           = 62
	pillTopDIP              = 18
	webView2ClientGUID      = `{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	dpiAwarePerMonitorV2    = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	startTimeout            = 20 * time.Second
	coinitApartmentThreaded = 0x2
	defaultAcrylicTintABGR  = 0x24201814 // liquid glass: nearly clear, a faint smoke so white icons read on any app
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
	Private uint32
}

type winRect struct{ Left, Top, Right, Bottom int32 }

type accentPolicy struct {
	AccentState   uint32
	AccentFlags   uint32
	GradientColor uint32
	AnimationID   uint32
}

type compositionData struct {
	Attrib uint32
	Data   unsafe.Pointer
	Size   uintptr
}

// surface is one native window hosting a WebView2.
type surface struct {
	name         string
	hwnd         uintptr
	web          *edge.Chromium
	clickThrough bool
	scale        float64
	onMessage    func(s *surface, msg string)
}

// shuttingDown is set once Actilo is closing, so WM_CLOSE really destroys
// the windows instead of asking the engine to quit again.
var shuttingDown atomic.Bool

var (
	surfacesMu sync.Mutex
	surfaces   = map[uintptr]*surface{}
	quitFn     func(reason string)
	wndProcCB  = windows.NewCallback(wndProc)
	classOnce  sync.Once
	classErr   error
	className  = windows.StringToUTF16Ptr("ActiloSurface")
)

type running struct {
	mu    sync.Mutex
	hwnds []uintptr
	once  sync.Once
}

func (r *running) Close() {
	r.once.Do(func() {
		shuttingDown.Store(true)
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, h := range r.hwnds {
			_, _, _ = procPostMessageW.Call(h, wmClose, 0, 0)
		}
	})
}

func start(ctx context.Context, opt Options) (Surfaces, error) {
	if !webView2Installed() {
		return nil, errors.New("Microsoft Edge WebView2 Runtime is not installed (https://go.microsoft.com/fwlink/p/?LinkId=2124703)")
	}
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessCtx.Call(dpiAwarePerMonitorV2)
	}
	dataDir := opt.DataDir
	if dataDir == "" {
		if d, err := os.UserCacheDir(); err == nil {
			dataDir = filepath.Join(d, "Actilo", "WebView2")
		}
	}
	scale := systemScale()
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)

	r := &running{}
	quitFn = opt.OnQuit
	type result struct {
		hwnd uintptr
		err  error
	}
	launch := func(s *surface, x, y, w, h int, exStyle uintptr, url string) <-chan result {
		ch := make(chan result, 1)
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			// WebView2 needs a single-threaded COM apartment on its UI thread.
			if hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded); int32(hr) < 0 {
				ch <- result{0, fmt.Errorf("initialize COM: 0x%08x", uint32(hr))}
				return
			}
			defer procCoUninitialize.Call()
			hwnd, err := create(s, x, y, w, h, exStyle, url, dataDir, opt.Debug)
			ch <- result{hwnd, err}
			if err == nil {
				messageLoop()
			}
		}()
		return ch
	}

	pillW, pillH := int(pillWidthDIP*scale), int(pillHeightDIP*scale)
	pill := &surface{name: "pill", scale: scale, onMessage: pillMessages(opt)}
	lens := &surface{name: "lens", scale: scale, clickThrough: true}

	// One at a time: WebView2 environments sharing a profile folder must not
	// be created concurrently.
	steps := []func() <-chan result{
		func() <-chan result {
			return launch(pill, (int(sw)-pillW)/2, int(pillTopDIP*scale), pillW, pillH,
				wsExTopmost|wsExToolWindow|wsExNoRedirectionBmp, opt.PillURL)
		},
		func() <-chan result {
			// One pixel shorter than the monitor, so Windows does not treat the
			// layer as a full-screen app and hide the taskbar.
			return launch(lens, 0, 0, int(sw), int(sh)-1,
				wsExTopmost|wsExToolWindow|wsExNoActivate|wsExTransparent|wsExLayered|wsExNoRedirectionBmp, opt.LensURL)
		},
	}
	var errs []string
	for _, step := range steps {
		select {
		case res := <-step():
			if res.err != nil {
				errs = append(errs, res.err.Error())
				continue
			}
			r.mu.Lock()
			r.hwnds = append(r.hwnds, res.hwnd)
			r.mu.Unlock()
		case <-time.After(startTimeout):
			errs = append(errs, "timed out starting WebView2")
		}
	}
	if len(errs) > 0 {
		r.Close()
		return nil, fmt.Errorf("desktop UI: %s", strings.Join(errs, "; "))
	}
	go func() {
		<-ctx.Done()
		r.Close()
	}()
	return r, nil
}

func registerClass() error {
	classOnce.Do(func() {
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassEx{
			Size:      uint32(unsafe.Sizeof(wndClassEx{})),
			WndProc:   wndProcCB,
			Cursor:    windows.Handle(cursor),
			ClassName: className,
		}
		if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
			classErr = fmt.Errorf("register window class: %v", err)
		}
	})
	return classErr
}

// create builds the window and its WebView2 on the calling (locked) thread.
func create(s *surface, x, y, w, h int, exStyle uintptr, url, dataDir string, debug bool) (uintptr, error) {
	if err := registerClass(); err != nil {
		return 0, err
	}
	title := windows.StringToUTF16Ptr("Actilo " + s.name)
	hwnd, _, cerr := procCreateWindowExW.Call(
		exStyle, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		wsPopup, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, 0, 0)
	if hwnd == 0 {
		return 0, fmt.Errorf("create %s window: %v", s.name, cerr)
	}
	s.hwnd = hwnd
	surfacesMu.Lock()
	surfaces[hwnd] = s
	surfacesMu.Unlock()

	off := int32(0)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaUseDarkMode, uintptr(unsafe.Pointer(&off)), 4)
	if s.clickThrough {
		_, _, _ = procSetLayeredWindowAttributes.Call(hwnd, 0, 255, lwaAlpha)
	} else {
		// The page draws the rounded glass itself, with smooth edges, and the
		// window stays fully transparent around it: your apps show through
		// as they are, with no blur. ACTILO_PILL_BLUR=1 brings back the
		// Windows acrylic blur (square, frosted) for those who prefer it.
		corner := int32(dwmwcpDoNotRound)
		_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaCornerPreference, uintptr(unsafe.Pointer(&corner)), 4)
		if pillBlur() {
			applyAcrylic(hwnd, defaultAcrylicTintABGR)
		}
	}
	if os.Getenv("ACTILO_SHOW_UI_IN_CAPTURE") != "1" {
		// Keep Actilo's own UI out of the screenshots the model sees.
		_, _, _ = procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeFromCapture)
	}
	_, _, _ = procShowWindow.Call(hwnd, swShowNoActivate)

	web := edge.NewChromium()
	web.DataPath = dataDir
	if !s.clickThrough {
		// The pill needs the microphone for voice input. go-webview2 reads the
		// permission kind incorrectly (every request arrives as "unknown"), so
		// both entries are set. Only the pill, which shows Actilo's own page,
		// gets this; the Lens layer gets no permissions.
		web.SetPermission(edge.CoreWebView2PermissionKindMicrophone, edge.CoreWebView2PermissionStateAllow)
		web.SetPermission(edge.CoreWebView2PermissionKindUnknownPermission, edge.CoreWebView2PermissionStateAllow)
	}
	if s.onMessage != nil {
		web.MessageCallback = func(m string) { s.onMessage(s, m) }
	}
	s.web = web
	if !web.Embed(hwnd) {
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0, fmt.Errorf("start WebView2 for the %s", s.name)
	}
	if c2 := web.GetController().GetICoreWebView2Controller2(); c2 != nil {
		_ = c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 0})
	}
	if settings, err := web.GetSettings(); err == nil {
		_ = settings.PutAreDefaultContextMenusEnabled(debug)
		_ = settings.PutAreDevToolsEnabled(debug)
		_ = settings.PutAreBrowserAcceleratorKeysEnabled(debug)
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutIsZoomControlEnabled(false)
		_ = settings.PutIsPinchZoomEnabled(false)
		_ = settings.PutIsSwipeNavigationEnabled(false)
	}
	web.Resize()
	web.Navigate(url)
	return hwnd, nil
}

func messageLoop() {
	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func lookup(hwnd uintptr) *surface {
	surfacesMu.Lock()
	defer surfacesMu.Unlock()
	return surfaces[hwnd]
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	s := lookup(hwnd)
	switch msg {
	case wmNcHitTest:
		if s != nil && s.clickThrough {
			return htTransparent
		}
	case wmMouseActivate:
		if s != nil && s.clickThrough {
			return maNoActivate
		}
	case wmSize:
		if s != nil && s.web != nil {
			s.web.Resize()
		}
	case wmMove:
		if s != nil && s.web != nil {
			_ = s.web.NotifyParentWindowPositionChanged()
		}
	case wmClose:
		// Alt+F4 on the pill means "quit Actilo": stop the engine too, instead
		// of leaving it running without a window.
		if s != nil && !s.clickThrough && !shuttingDown.Load() && quitFn != nil {
			go quitFn("the pill window was closed (Alt+F4 while the pill had focus, or Windows closed it)")
			return 0
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		surfacesMu.Lock()
		delete(surfaces, hwnd)
		surfacesMu.Unlock()
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// pillMessages handles requests from the pill page (window.chrome.webview.postMessage).
func pillMessages(opt Options) func(s *surface, raw string) {
	return func(s *surface, raw string) {
		var m struct {
			Cmd    string  `json:"cmd"`
			Height float64 `json:"height"`
			Radius float64 `json:"radius"`
			URL    string  `json:"url"`
		}
		if json.Unmarshal([]byte(raw), &m) != nil {
			return
		}
		switch m.Cmd {
		case "drag":
			_, _, _ = procReleaseCapture.Call()
			_, _, _ = procPostMessageW.Call(s.hwnd, wmNcLButtonDown, htCaption, 0)
		case "resize":
			if m.Height < 40 || m.Height > 720 {
				return
			}
			var rc winRect
			_, _, _ = procGetWindowRect.Call(s.hwnd, uintptr(unsafe.Pointer(&rc)))
			h := int32(m.Height * s.scale)
			w := rc.Right - rc.Left
			_, _, _ = procSetWindowPos.Call(s.hwnd, hwndTopmost, uintptr(rc.Left), uintptr(rc.Top),
				uintptr(w), uintptr(h), swpNoActivate)
			if pillBlur() {
				setShape(s.hwnd, int(w), int(h), int(m.Radius*s.scale))
			}
		case "release":
			// After a request is sent, give the keyboard back to the user's
			// app so the agent's keys land there, not in the pill.
			if t := topForeignWindow(); t != 0 {
				_, _, _ = procSetForegroundWindow.Call(t)
			}
		case "focus":
			_, _, _ = procSetForegroundWindow.Call(s.hwnd)
			s.web.Focus()
		case "open":
			// Only Actilo's own pages, its download page and the pages where
			// providers give out keys, in the user's default browser.
			if mayOpen(opt.PillURL, m.URL) {
				_ = windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(m.URL), nil, nil, 1)
			}
		case "quit":
			if opt.OnQuit != nil {
				go opt.OnQuit("Quit Actilo in the pill menu")
			}
		}
	}
}

// mayOpen reports whether the pill page may send the browser to u.
func mayOpen(pillURL, u string) bool {
	return pillURL != "" && strings.HasPrefix(u, baseOf(pillURL)) || catalog.IsKeyURL(u) || u == update.PageURL
}

// applyAcrylic puts Windows' acrylic blur behind the window. Unlike the
// DWM system backdrop, it stays on when the window is not focused, which an
// always-on-top pill needs. tint is ABGR.
func applyAcrylic(hwnd uintptr, tint uint32) {
	if procSetWindowCompositionAttr.Find() != nil {
		return
	}
	policy := accentPolicy{AccentState: accentAcrylicBlur, AccentFlags: 2, GradientColor: tint}
	data := compositionData{Attrib: wcaAccentPolicy, Data: unsafe.Pointer(&policy), Size: unsafe.Sizeof(policy)}
	_, _, _ = procSetWindowCompositionAttr.Call(hwnd, uintptr(unsafe.Pointer(&data)))
}

func systemScale() float64 {
	if procGetDpiForSystem.Find() == nil {
		if dpi, _, _ := procGetDpiForSystem.Call(); dpi > 0 {
			return float64(dpi) / 96
		}
	}
	return 1
}

// webView2Installed checks the Evergreen runtime registration (machine or user).
func webView2Installed() bool {
	keys := []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + webView2ClientGUID},
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\EdgeUpdate\Clients\` + webView2ClientGUID},
		{registry.CURRENT_USER, `Software\Microsoft\EdgeUpdate\Clients\` + webView2ClientGUID},
	}
	for _, k := range keys {
		key, err := registry.OpenKey(k.root, k.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := key.GetStringValue("pv")
		key.Close()
		if err == nil && v != "" && v != "0.0.0.0" {
			return true
		}
	}
	return false
}

// baseOf returns scheme://host/ of a URL.
func baseOf(u string) string {
	i := strings.Index(u, "://")
	if i < 0 {
		return u
	}
	j := strings.Index(u[i+3:], "/")
	if j < 0 {
		return u + "/"
	}
	return u[:i+3+j+1]
}

// setShape clips the window to a rounded rectangle (a capsule when radius is
// half the height). The acrylic backdrop follows the same shape.
func setShape(hwnd uintptr, w, h, radius int) {
	if radius <= 0 {
		return
	}
	if radius*2 > h {
		radius = h / 2
	}
	rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(radius*2), uintptr(radius*2))
	if rgn != 0 {
		// The system owns the region after SetWindowRgn succeeds.
		_, _, _ = procSetWindowRgn.Call(hwnd, rgn, 1)
	}
}

// topForeignWindow returns the highest normal app window that is not Actilo's.
func topForeignWindow() uintptr {
	self := uint32(os.Getpid())
	h, _, _ := procGetTopWindow.Call(0)
	for i := 0; h != 0 && i < 2000; i++ {
		var pid uint32
		_, _, _ = procGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
		vis, _, _ := procIsWindowVisible.Call(h)
		ic, _, _ := procIsIconic.Call(h)
		n, _, _ := procGetWindowTextLengthW.Call(h)
		ex, _, _ := procGetWindowLongPtrW.Call(h, ^uintptr(19)) // GWL_EXSTYLE
		if pid != self && vis != 0 && ic == 0 && n > 0 && ex&wsExToolWindow == 0 {
			return h
		}
		h, _, _ = procGetWindow.Call(h, 2) // GW_HWNDNEXT
	}
	return 0
}

// pillBlur reports whether the pill uses the Windows acrylic blur.
func pillBlur() bool { return os.Getenv("ACTILO_PILL_BLUR") == "1" }
