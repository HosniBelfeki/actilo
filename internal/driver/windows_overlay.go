//go:build windows

package driver

import (
	"context"
	"image/color"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procShowWindow               = user32.NewProc("ShowWindow")
	procUpdateLayeredWindow      = user32.NewProc("UpdateLayeredWindow")
	procSetWindowDisplayAffinity = user32.NewProc("SetWindowDisplayAffinity")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procPeekMessageW             = user32.NewProc("PeekMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procCreateDIBSection         = gdi32.NewProc("CreateDIBSection")
	procCreateFontW              = gdi32.NewProc("CreateFontW")
	procSetTextColor             = gdi32.NewProc("SetTextColor")
	procSetBkMode                = gdi32.NewProc("SetBkMode")
	procDrawTextW                = user32.NewProc("DrawTextW")
	procGetTextExtentPoint32W    = gdi32.NewProc("GetTextExtentPoint32W")
)

const (
	wsExTopMost     = 0x00000008
	wsExTransparent = 0x00000020
	wsExToolWindow  = 0x00000080
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000
	wsPopup         = 0x80000000

	swShowNA              = 8
	ulwAlpha              = 0x00000002
	wdaExcludeFromCapture = 0x00000011
	pmRemove              = 0x0001
	dtCenter              = 0x00000001
	dtVCenter             = 0x00000004
	dtSingleLine          = 0x00000020
	transparentBk         = 1
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type winSize struct {
	Cx int32
	Cy int32
}

type blendFunction struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// windowsOverlay maintains a full-screen WS_EX_LAYERED | WS_EX_TRANSPARENT |
// WS_EX_TOPMOST window excluded from screen capture via WDA_EXCLUDEFROMCAPTURE.
type windowsOverlay struct {
	mu          sync.Mutex
	shapes      []OverlayShape
	cursorX     int
	cursorY     int
	showCursor  bool
	banner      string
	amberBorder bool
	lensState   string
	lensCaption string
	webUI       bool
	guidesOnly  bool
	dirty       bool
}

// SetWebUI turns off the native lens and banner when the web UI draws them.
func (o *windowsOverlay) SetWebUI(on bool) {
	o.mu.Lock()
	o.webUI = on
	o.dirty = true
	o.mu.Unlock()
}

// setGuidesOnly leaves only the guides (boxes, arrows, labels) to this layer,
// because the presence layer shows who is in control and what happens.
func (o *windowsOverlay) setGuidesOnly(on bool) {
	o.mu.Lock()
	o.guidesOnly = on
	o.dirty = true
	o.mu.Unlock()
}

// SetCompanion sets the Actilo Lens state and caption drawn next to the cursor.
func (o *windowsOverlay) SetCompanion(state, caption string) {
	o.mu.Lock()
	o.lensState = state
	o.lensCaption = caption
	o.dirty = true
	o.mu.Unlock()
}

func newWindowsOverlay() *windowsOverlay {
	return &windowsOverlay{dirty: true}
}

func (o *windowsOverlay) SetShapes(shapes []OverlayShape) {
	o.mu.Lock()
	o.shapes = shapes
	o.dirty = true
	o.mu.Unlock()
}

func (o *windowsOverlay) SetCursor(px, py int) {
	o.mu.Lock()
	o.cursorX = px
	o.cursorY = py
	o.showCursor = true
	o.dirty = true
	o.mu.Unlock()
}

func (o *windowsOverlay) SetBanner(text string, amber bool) {
	o.mu.Lock()
	o.banner = text
	o.amberBorder = amber
	o.dirty = true
	o.mu.Unlock()
}

func (o *windowsOverlay) Run(ctx context.Context) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("ActiloOverlayClass")
	winName, _ := syscall.UTF16PtrFromString("Actilo Overlay")

	wndProc := syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	})

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   wndProc,
		HInstance:     hInst,
		LpszClassName: clsName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	sw, sh := winScreenSize()
	if sw <= 0 || sh <= 0 {
		sw, sh = 1920, 1080
	}
	// One pixel shorter than the monitor: Windows treats an always-on-top
	// window that covers the whole monitor as a full-screen app and hides the
	// taskbar behind it.
	sh--

	exStyle := uintptr(wsExTopMost | wsExLayered | wsExTransparent | wsExToolWindow | wsExNoActivate)
	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(winName)),
		uintptr(wsPopup),
		0, 0, uintptr(sw), uintptr(sh),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}
	defer procDestroyWindow.Call(hwnd)

	// Keep the overlay out of the screenshots the model sees, unless a demo is
	// being recorded (ACTILO_SHOW_UI_IN_CAPTURE=1).
	if os.Getenv("ACTILO_SHOW_UI_IN_CAPTURE") != "1" {
		_, _, _ = procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeFromCapture)
	}
	procShowWindow.Call(hwnd, swShowNA)

	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	var msg winMsg
	for {
		for {
			has, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
			if has == 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			o.mu.Lock()
			dirty := o.dirty
			o.dirty = false
			shapes := append([]OverlayShape(nil), o.shapes...)
			cx, cy, showCur := o.cursorX, o.cursorY, o.showCursor
			banner, amber := o.banner, o.amberBorder
			lens := lensView{state: o.lensState, caption: o.lensCaption}
			if o.webUI {
				// The web Lens (lens.html) draws the companion, the banner and
				// the annotations with real typography; this layer stays empty.
				lens = lensView{}
				banner, amber = "", false
				shapes = nil
			}
			if o.guidesOnly {
				lens = lensView{}
				banner, amber = "", false
			}
			o.mu.Unlock()

			if dirty {
				o.paint(hwnd, sw, sh, shapes, cx, cy, showCur, banner, amber, lens)
			}
		}
	}
}

func (o *windowsOverlay) paint(
	hwnd uintptr,
	sw, sh int,
	shapes []OverlayShape,
	cx, cy int,
	showCur bool,
	banner string,
	amber bool,
	lens lensView,
) {
	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return
	}
	defer procDeleteDC.Call(hdcMem)

	bi := bitmapInfo{
		BmiHeader: bitmapInfoHeader{
			BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			BiWidth:       int32(sw),
			BiHeight:      -int32(sh),
			BiPlanes:      1,
			BiBitCount:    32,
			BiCompression: 0,
		},
	}

	var bitsPtr unsafe.Pointer
	hBitmap, _, _ := procCreateDIBSection.Call(hdcMem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bitsPtr)), 0, 0)
	if hBitmap == 0 || bitsPtr == nil {
		return
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	defer procSelectObject.Call(hdcMem, oldObj)

	pix := unsafe.Slice((*byte)(bitsPtr), sw*sh*4)
	img := &overlayCanvas{pix: pix, w: sw, h: sh}

	if amber {
		img.strokeRect(3, 3, sw-4, sh-4, 5, color.RGBA{R: 245, G: 158, B: 11, A: 240})
	}

	for _, s := range shapes {
		col := parseHexColor(s.Color, color.RGBA{R: 56, G: 189, B: 248, A: 245})
		px := (s.X * sw) / 1000
		py := (s.Y * sh) / 1000
		px2 := (s.X2 * sw) / 1000
		py2 := (s.Y2 * sh) / 1000

		switch s.Kind {
		case "rect":
			x1, x2 := min2(px, px2), max2(px, px2)
			y1, y2 := min2(py, py2), max2(py, py2)
			img.fillRect(x1, y1, x2, y2, color.RGBA{R: col.R, G: col.G, B: col.B, A: 30})
			img.strokeRect(x1, y1, x2, y2, 3, col)
		case "circle", "point":
			r := (s.Radius * sw) / 1000
			if r <= 0 {
				r = 24
			}
			img.fillCircle(px, py, r, color.RGBA{R: col.R, G: col.G, B: col.B, A: 36})
			img.strokeCircle(px, py, r, 3, col)
			img.strokeCircle(px, py, r+7, 2, color.RGBA{R: col.R, G: col.G, B: col.B, A: 130})
		case "arrow", "line":
			img.drawLine(px, py, px2, py2, 4, col)
			img.fillCircle(px2, py2, 7, col)
		}

	}

	// Actilo Lens: reticle at the exact point, glass lens on a tether.
	lensOn := lens.state != "" && (showCur || lens.state != "idle")
	if lensOn && !showCur {
		// No target yet: rest above the bottom center of the screen.
		cx, cy = sw/2-40, sh-190
	}
	var capRect [4]int
	if lensOn {
		capRect = drawLens(img, cx, cy, lens)
	}

	if banner != "" {
		bw := min2(680, sw-80)
		bh := 44
		bx := (sw - bw) / 2
		by := sh - 86
		img.fillRect(bx, by, bx+bw, by+bh, color.RGBA{R: 15, G: 23, B: 42, A: 225})
		img.strokeRect(bx, by, bx+bw, by+bh, 2, color.RGBA{R: 56, G: 189, B: 248, A: 220})
	}

	// Render crisp Segoe UI text via GDI into the DIB after alpha shapes
	fontName, _ := syscall.UTF16PtrFromString("Segoe UI")
	fontHeight := int32(-16)
	hFont, _, _ := procCreateFontW.Call(
		uintptr(fontHeight), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(fontName)),
	)
	if hFont != 0 {
		oldFont, _, _ := procSelectObject.Call(hdcMem, hFont)
		procSetBkMode.Call(hdcMem, transparentBk)
		procSetTextColor.Call(hdcMem, 0x00FFFFFF) // BGR white

		// Annotation labels (fallback when the web Lens is not running): a
		// plate sized to the text, kept on screen, stacked so labels never
		// overlap each other.
		var placed [][4]int
		for _, s := range shapes {
			if s.Text == "" {
				continue
			}
			col := parseHexColor(s.Color, color.RGBA{R: 56, G: 189, B: 248, A: 245})
			px := (s.X * sw) / 1000
			py := (s.Y * sh) / 1000
			txt, _ := syscall.UTF16FromString(truncateRunes(s.Text, 60))
			tw := textWidth(hdcMem, txt)
			plate := placeLabel(px, py, tw+28, 32, sw, sh, placed)
			placed = append(placed, plate)
			img.fillRect(plate[0], plate[1], plate[2], plate[3], color.RGBA{R: 17, G: 20, B: 31, A: 235})
			img.fillRect(plate[0], plate[1], plate[0]+4, plate[3], col)
			rc := winRect{Left: int32(plate[0] + 16), Top: int32(plate[1]), Right: int32(plate[2] - 10), Bottom: int32(plate[3])}
			procDrawTextW.Call(hdcMem, uintptr(unsafe.Pointer(&txt[0])), uintptr(len(txt)-1), uintptr(unsafe.Pointer(&rc)), dtVCenter|dtSingleLine)
		}

		if lensOn && lens.caption != "" {
			rc := winRect{Left: int32(capRect[0] + 24), Top: int32(capRect[1]), Right: int32(capRect[2] - 10), Bottom: int32(capRect[3])}
			txt, _ := syscall.UTF16FromString(lens.caption)
			procDrawTextW.Call(hdcMem, uintptr(unsafe.Pointer(&txt[0])), uintptr(len(txt)-1), uintptr(unsafe.Pointer(&rc)), dtVCenter|dtSingleLine)
		}

		if banner != "" {
			bw := min2(680, sw-80)
			bx := (sw - bw) / 2
			by := sh - 86
			rc := winRect{Left: int32(bx + 14), Top: int32(by), Right: int32(bx + bw - 14), Bottom: int32(by + 44)}
			txt, _ := syscall.UTF16FromString(banner)
			procDrawTextW.Call(hdcMem, uintptr(unsafe.Pointer(&txt[0])), uintptr(len(txt)-1), uintptr(unsafe.Pointer(&rc)), dtCenter|dtVCenter|dtSingleLine)
		}

		procSelectObject.Call(hdcMem, oldFont)
		procDeleteObject.Call(hFont)
	}

	// Force opaque alpha on non-zero GDI text pixels where alpha was still 0
	for i := 0; i < len(pix); i += 4 {
		if pix[i+3] == 0 && (pix[i] != 0 || pix[i+1] != 0 || pix[i+2] != 0) {
			pix[i+3] = 255
		}
	}

	ptDst := winPoint{0, 0}
	ptSrc := winPoint{0, 0}
	sz := winSize{Cx: int32(sw), Cy: int32(sh)}
	bf := blendFunction{BlendOp: 0, BlendFlags: 0, SourceConstantAlpha: 255, AlphaFormat: 1}

	procUpdateLayeredWindow.Call(
		hwnd,
		hdcScreen,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		hdcMem,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&bf)),
		ulwAlpha,
	)
}

type lensView struct {
	state   string
	caption string
}

// lensColor mirrors internal/companion styles.
func lensColor(state string) color.RGBA {
	switch state {
	case "listening", "working":
		return color.RGBA{R: 34, G: 211, B: 238, A: 255}
	case "approval":
		return color.RGBA{R: 245, G: 184, B: 61, A: 255}
	case "dry_run":
		return color.RGBA{R: 167, G: 139, B: 250, A: 255}
	case "guide":
		return color.RGBA{R: 45, G: 212, B: 191, A: 255}
	case "error":
		return color.RGBA{R: 255, G: 93, B: 115, A: 255}
	case "done":
		return color.RGBA{R: 52, G: 211, B: 153, A: 255}
	case "handoff":
		return color.RGBA{R: 184, G: 196, B: 218, A: 255}
	default:
		return color.RGBA{R: 124, G: 92, B: 255, A: 255}
	}
}

// drawLens paints the reticle, tether, lens and caption capsule, and returns
// the capsule rectangle (x1, y1, x2, y2) for the text pass.
func drawLens(img *overlayCanvas, cx, cy int, lens lensView) [4]int {
	col := lensColor(lens.state)
	soft := color.RGBA{R: col.R, G: col.G, B: col.B, A: 150}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 245}
	glass := color.RGBA{R: 10, G: 16, B: 34, A: 228}

	// Reticle
	img.strokeCircle(cx, cy, 12, 3, color.RGBA{R: 5, G: 7, B: 15, A: 110})
	if lens.state == "dry_run" {
		img.strokeArcDashed(cx, cy, 9, 2, col)
	} else {
		img.strokeCircle(cx, cy, 9, 2, col)
	}
	img.fillCircle(cx, cy, 2, white)
	if lens.state == "working" || lens.state == "approval" {
		for _, d := range [][2]int{{-1, -1}, {1, -1}, {-1, 1}, {1, 1}} {
			bx, by := cx+d[0]*16, cy+d[1]*16
			img.fillRect(min2(bx, bx-d[0]*6), by-1, max2(bx, bx-d[0]*6), by+1, col)
			img.fillRect(bx-1, min2(by, by-d[1]*6), bx+1, max2(by, by-d[1]*6), col)
		}
	}

	// Tether and lens. Both flip away from the right and bottom edges.
	w := 48 + 10*len([]rune(lens.caption))
	sx, sy := 1, 1
	if cx+32+26+w > img.w-8 {
		sx = -1
	}
	if cy+32+40 > img.h-8 {
		sy = -1
	}
	lx, ly := cx+32*sx, cy+32*sy
	img.drawLine(cx+7*sx, cy+7*sy, lx-13*sx, ly-13*sy, 2, soft)
	img.fillCircle(lx, ly, 22, color.RGBA{R: col.R, G: col.G, B: col.B, A: 40}) // glow
	img.fillCircle(lx, ly, 17, glass)
	img.fillCircle(lx-5, ly-6, 7, color.RGBA{R: 255, G: 255, B: 255, A: 34}) // specular
	if lens.state == "dry_run" {
		img.strokeArcDashed(lx, ly, 17, 3, col)
	} else {
		img.strokeCircle(lx, ly, 17, 3, col)
	}

	// Glyph
	switch lens.state {
	case "done":
		img.drawLine(lx-7, ly, lx-2, ly+5, 3, white)
		img.drawLine(lx-2, ly+5, lx+7, ly-5, 3, white)
	case "error":
		img.drawLine(lx, ly-7, lx, ly+2, 3, white)
		img.fillCircle(lx, ly+7, 2, white)
	case "approval":
		img.fillRect(lx-6, ly-7, lx-2, ly+7, white)
		img.fillRect(lx+2, ly-7, lx+6, ly+7, white)
	case "thinking":
		for _, dx := range []int{-6, 0, 6} {
			img.fillCircle(lx+dx, ly, 2, white)
		}
	case "listening":
		for i, hgt := range []int{4, 7, 9, 7, 4} {
			x := lx - 8 + i*4
			img.fillRect(x, ly-hgt, x+1, ly+hgt, white)
		}
	case "working":
		img.fillTriangle(lx-6, ly-8, lx+7, ly-1, lx-2, ly+7, white)
	case "dry_run", "guide":
		img.strokeCircle(lx, ly, 7, 2, white)
		img.fillCircle(lx, ly, 2, white)
	case "handoff":
		img.fillRect(lx-6, ly-1, lx+6, ly+6, white)
		for _, x := range []int{-5, -1, 3} {
			img.fillRect(lx+x, ly-7, lx+x+2, ly, white)
		}
	default: // idle: the G arc
		img.strokeArc(lx, ly, 8, 3, 50, 360, white)
		img.fillRect(lx+1, ly-1, lx+8, ly+1, white)
	}

	// Caption capsule (text is drawn later with GDI)
	if lens.caption == "" {
		return [4]int{}
	}
	x1, y1 := lx+26, ly-14
	if sx < 0 {
		x1 = lx - 26 - w
	}
	x2, y2 := x1+w, ly+14
	img.fillCircle(x1+14, ly, 14, glass)
	img.fillCircle(x2-14, ly, 14, glass)
	img.fillRect(x1+14, y1, x2-14, y2, glass)
	img.fillCircle(x1+14, ly, 4, col)
	return [4]int{x1, y1, x2, y2}
}

type overlayCanvas struct {
	pix []byte
	w   int
	h   int
}

func (c *overlayCanvas) blendBGRA(x, y int, col color.RGBA) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || col.A == 0 {
		return
	}
	idx := (y*c.w + x) * 4
	sa := uint32(col.A)
	inv := 255 - sa
	// Premultiplied BGRA
	pr := (uint32(col.R) * sa) / 255
	pg := (uint32(col.G) * sa) / 255
	pb := (uint32(col.B) * sa) / 255

	c.pix[idx+0] = uint8(min2(255, int(pb+(uint32(c.pix[idx+0])*inv)/255)))
	c.pix[idx+1] = uint8(min2(255, int(pg+(uint32(c.pix[idx+1])*inv)/255)))
	c.pix[idx+2] = uint8(min2(255, int(pr+(uint32(c.pix[idx+2])*inv)/255)))
	c.pix[idx+3] = uint8(min2(255, int(sa+(uint32(c.pix[idx+3])*inv)/255)))
}

func (c *overlayCanvas) fillRect(x1, y1, x2, y2 int, col color.RGBA) {
	x1, x2 = max2(0, x1), min2(c.w-1, x2)
	y1, y2 = max2(0, y1), min2(c.h-1, y2)
	for y := y1; y <= y2; y++ {
		for x := x1; x <= x2; x++ {
			c.blendBGRA(x, y, col)
		}
	}
}

func (c *overlayCanvas) strokeRect(x1, y1, x2, y2, thick int, col color.RGBA) {
	c.fillRect(x1, y1, x2, y1+thick-1, col)
	c.fillRect(x1, y2-thick+1, x2, y2, col)
	c.fillRect(x1, y1, x1+thick-1, y2, col)
	c.fillRect(x2-thick+1, y1, x2, y2, col)
}

func (c *overlayCanvas) fillCircle(cx, cy, r int, col color.RGBA) {
	r2 := r * r
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			if dx*dx+dy*dy <= r2 {
				c.blendBGRA(cx+dx, cy+dy, col)
			}
		}
	}
}

func (c *overlayCanvas) strokeCircle(cx, cy, r, thick int, col color.RGBA) {
	outer := r * r
	inner := max2(0, r-thick)
	inner2 := inner * inner
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			d2 := dx*dx + dy*dy
			if d2 <= outer && d2 >= inner2 {
				c.blendBGRA(cx+dx, cy+dy, col)
			}
		}
	}
}

// strokeArc draws a ring segment from startDeg to endDeg (0 = right, clockwise).
func (c *overlayCanvas) strokeArc(cx, cy, r, thick int, startDeg, endDeg float64, col color.RGBA) {
	outer, inner := r*r, max2(0, r-thick)*max2(0, r-thick)
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			d2 := dx*dx + dy*dy
			if d2 > outer || d2 < inner {
				continue
			}
			a := math.Atan2(float64(dy), float64(dx)) * 180 / math.Pi
			if a < 0 {
				a += 360
			}
			if a >= startDeg && a <= endDeg {
				c.blendBGRA(cx+dx, cy+dy, col)
			}
		}
	}
}

// strokeArcDashed draws a dashed ring (dry-run look).
func (c *overlayCanvas) strokeArcDashed(cx, cy, r, thick int, col color.RGBA) {
	for a := 0.0; a < 360; a += 30 {
		c.strokeArc(cx, cy, r, thick, a, a+18, col)
	}
}

// fillTriangle fills a triangle using a bounding-box edge test.
func (c *overlayCanvas) fillTriangle(x1, y1, x2, y2, x3, y3 int, col color.RGBA) {
	edge := func(ax, ay, bx, by, px, py int) int { return (bx-ax)*(py-ay) - (by-ay)*(px-ax) }
	minX, maxX := min2(x1, min2(x2, x3)), max2(x1, max2(x2, x3))
	minY, maxY := min2(y1, min2(y2, y3)), max2(y1, max2(y2, y3))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			e1, e2, e3 := edge(x1, y1, x2, y2, x, y), edge(x2, y2, x3, y3, x, y), edge(x3, y3, x1, y1, x, y)
			if (e1 >= 0 && e2 >= 0 && e3 >= 0) || (e1 <= 0 && e2 <= 0 && e3 <= 0) {
				c.blendBGRA(x, y, col)
			}
		}
	}
}

func (c *overlayCanvas) drawLine(x1, y1, x2, y2, thick int, col color.RGBA) {
	dist := math.Hypot(float64(x2-x1), float64(y2-y1))
	steps := int(dist) + 1
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(max2(1, steps))
		x := int(math.Round(float64(x1) + t*float64(x2-x1)))
		y := int(math.Round(float64(y1) + t*float64(y2-y1)))
		c.fillCircle(x, y, max2(1, thick/2), col)
	}
}

func parseHexColor(s string, fallback color.RGBA) color.RGBA {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		switch strings.ToLower(s) {
		case "red":
			return color.RGBA{R: 239, G: 68, B: 68, A: 245}
		case "green":
			return color.RGBA{R: 16, G: 185, B: 129, A: 245}
		case "amber", "yellow", "orange":
			return color.RGBA{R: 245, G: 158, B: 11, A: 245}
		case "purple":
			return color.RGBA{R: 168, G: 85, B: 247, A: 245}
		default:
			return fallback
		}
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return fallback
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8((v >> 8) & 0xFF), B: uint8(v & 0xFF), A: 245}
}

func min2(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max2(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// textWidth measures a UTF-16 string (with its trailing NUL) in the DC's font.
func textWidth(hdc uintptr, txt []uint16) int {
	if len(txt) <= 1 {
		return 0
	}
	var sz winSize
	ok, _, _ := procGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&txt[0])), uintptr(len(txt)-1), uintptr(unsafe.Pointer(&sz)))
	if ok == 0 {
		return 9 * (len(txt) - 1)
	}
	return int(sz.Cx)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
