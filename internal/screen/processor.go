// Package screen handles pure-Go screenshot downscaling, optional 0..1000
// coordinate grid rendering, fast JPEG encoding, and perceptual frame-diffing
// for Actilo's screen-settle detector.
package screen

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
)

// Frame is a captured and optionally annotated screen image ready for an LLM.
type Frame struct {
	JPEG         []byte
	RawWidth     int
	RawHeight    int
	ScaledWidth  int
	ScaledHeight int
	Signature    uint64 // 8x8 perceptual dHash for ultra-fast settle detection
}

// Processor transforms raw RGBA/NRGBA images into compact JPEG frames and
// maps normalized 0..1000 coordinates back to physical screen pixels.
type Processor struct {
	MaxWidth    int
	JPEGQuality int
	DrawGrid    bool
}

// NewProcessor creates a Processor with sane bounds.
func NewProcessor(maxWidth, jpegQuality int, drawGrid bool) Processor {
	if maxWidth < 320 {
		maxWidth = 1280
	}
	if jpegQuality < 10 || jpegQuality > 100 {
		jpegQuality = 78
	}
	return Processor{
		MaxWidth:    maxWidth,
		JPEGQuality: jpegQuality,
		DrawGrid:    drawGrid,
	}
}

// Process converts a raw screenshot image into a scaled JPEG Frame with dHash.
func (p Processor) Process(img image.Image) (Frame, error) {
	if img == nil {
		return Frame{}, fmt.Errorf("nil image")
	}
	bounds := img.Bounds()
	rawW, rawH := bounds.Dx(), bounds.Dy()
	if rawW <= 0 || rawH <= 0 {
		return Frame{}, fmt.Errorf("invalid image dimensions %dx%d", rawW, rawH)
	}

	scaledW, scaledH := rawW, rawH
	var work *image.RGBA
	if rawW > p.MaxWidth {
		scaledW = p.MaxWidth
		scaledH = int(math.Round(float64(rawH) * float64(scaledW) / float64(rawW)))
		if scaledH < 1 {
			scaledH = 1
		}
		work = resize(img, scaledW, scaledH)
	} else {
		work = image.NewRGBA(image.Rect(0, 0, rawW, rawH))
		draw.Draw(work, work.Bounds(), img, bounds.Min, draw.Src)
	}

	// From the raw image, like the one that waiting for the screen compares it to.
	sig := ComputeDHash(img)

	if p.DrawGrid {
		drawNormalizedGrid(work)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, work, &jpeg.Options{Quality: p.JPEGQuality}); err != nil {
		return Frame{}, fmt.Errorf("encode jpeg: %w", err)
	}

	return Frame{
		JPEG:         buf.Bytes(),
		RawWidth:     rawW,
		RawHeight:    rawH,
		ScaledWidth:  scaledW,
		ScaledHeight: scaledH,
		Signature:    sig,
	}, nil
}

// MapNormalized converts a 0..1000 coordinate to physical screen pixel coords.
func MapNormalized(nx, ny, screenW, screenH int) (int, int) {
	nx = clamp(nx, 0, 1000)
	ny = clamp(ny, 0, 1000)
	px := int(math.Round(float64(nx) / 1000.0 * float64(maxInt(screenW-1, 0))))
	py := int(math.Round(float64(ny) / 1000.0 * float64(maxInt(screenH-1, 0))))
	return px, py
}

// ComputeDHash computes a 64-bit horizontal gradient perceptual hash on a 9x8
// grayscale downsample. Used for O(1) microsecond screen-change detection.
func ComputeDHash(img image.Image) uint64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return 0
	}
	var luma [8][9]uint32
	for gy := 0; gy < 8; gy++ {
		sy := b.Min.Y + (gy*h)/8
		for gx := 0; gx < 9; gx++ {
			sx := b.Min.X + (gx*w)/9
			r, g, bl, _ := img.At(sx, sy).RGBA()
			// Standard Rec.601 luminance
			luma[gy][gx] = (299*r + 587*g + 114*bl) / 1000
		}
	}
	var hash uint64
	var bit uint
	for gy := 0; gy < 8; gy++ {
		for gx := 0; gx < 8; gx++ {
			if luma[gy][gx] > luma[gy][gx+1] {
				hash |= 1 << bit
			}
			bit++
		}
	}
	return hash
}

// HammingDistance returns the number of differing bits between two dHashes.
func HammingDistance(a, b uint64) int {
	x := a ^ b
	count := 0
	for x != 0 {
		x &= x - 1
		count++
	}
	return count
}

// drawNormalizedGrid renders subtle translucent 100-unit grid lines (every 10%
// of the 0..1000 space) and tick badges so vision models place clicks accurately
// on the first try without obscuring UI controls.
func drawNormalizedGrid(dst *image.RGBA) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	pix := dst.Pix
	stride := dst.Stride

	for step := 100; step < 1000; step += 100 {
		alpha := uint32(50)
		if step == 500 {
			alpha = 90
		}
		inv := 255 - alpha
		x := (step * w) / 1000
		if x >= 0 && x < w {
			for y := 0; y < h; y++ {
				off := y*stride + x*4
				pix[off+0] = uint8((56*alpha + uint32(pix[off+0])*inv) / 255)
				pix[off+1] = uint8((189*alpha + uint32(pix[off+1])*inv) / 255)
				pix[off+2] = uint8((248*alpha + uint32(pix[off+2])*inv) / 255)
			}
		}
		y := (step * h) / 1000
		if y >= 0 && y < h {
			rowOff := y * stride
			for x2 := 0; x2 < w; x2++ {
				off := rowOff + x2*4
				pix[off+0] = uint8((56*alpha + uint32(pix[off+0])*inv) / 255)
				pix[off+1] = uint8((189*alpha + uint32(pix[off+1])*inv) / 255)
				pix[off+2] = uint8((248*alpha + uint32(pix[off+2])*inv) / 255)
			}
		}
	}
}

// resize scales src to dstW x dstH. When it shrinks, every pixel of the source
// counts, so thin letters stay readable instead of losing strokes.
func resize(src image.Image, dstW, dstH int) *image.RGBA {
	in, ok := src.(*image.RGBA)
	if !ok {
		in = image.NewRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy()))
		draw.Draw(in, in.Bounds(), src, src.Bounds().Min, draw.Src)
	}
	srcW, srcH := in.Bounds().Dx(), in.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	// The part of the source that each column covers, at least one pixel.
	from, to := spans(srcW, dstW)
	top, bottom := spans(srcH, dstH)
	for y := 0; y < dstH; y++ {
		row := dst.Pix[y*dst.Stride:]
		for x := 0; x < dstW; x++ {
			var r, g, b uint32
			for sy := top[y]; sy < bottom[y]; sy++ {
				line := in.Pix[sy*in.Stride:]
				for sx := from[x]; sx < to[x]; sx++ {
					p := line[sx*4 : sx*4+3 : sx*4+3]
					r += uint32(p[0])
					g += uint32(p[1])
					b += uint32(p[2])
				}
			}
			n := uint32((bottom[y] - top[y]) * (to[x] - from[x]))
			row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = uint8((r+n/2)/n), uint8((g+n/2)/n), uint8((b+n/2)/n), 255
		}
	}
	return dst
}

func spans(src, dst int) (from, to []int) {
	from, to = make([]int, dst), make([]int, dst)
	for i := range from {
		from[i] = min(i*src/dst, src-1)
		to[i] = min(max(((i+1)*src+dst-1)/dst, from[i]+1), src)
	}
	return from, to
}

// Area is a part of the screen on the 0 to 1000 grid.
type Area struct{ X1, Y1, X2, Y2 int }

// minZoom is the smallest side of a zoomed area. A smaller one has no context.
const minZoom = 60

// NewArea sorts the corners and widens a small area around its middle.
func NewArea(x1, y1, x2, y2 int) Area {
	side := func(a, b int) (int, int) {
		a, b = min(a, b), max(a, b)
		if grow := minZoom - (b - a); grow > 0 {
			a = clamp(a-grow/2, 0, 1000-minZoom)
			b = a + minZoom
		}
		return a, b
	}
	var z Area
	z.X1, z.X2 = side(clamp(x1, 0, 1000), clamp(x2, 0, 1000))
	z.Y1, z.Y2 = side(clamp(y1, 0, 1000), clamp(y2, 0, 1000))
	return z
}

// Zoom returns a JPEG of one area in the full detail of the screen. A small
// area is enlarged up to three times, which helps models read tiny text.
func (p Processor) Zoom(img image.Image, z Area) ([]byte, error) {
	crop, err := cut(img, z)
	if err != nil {
		return nil, err
	}
	out := enlarge(crop, math.Min(3, p.fit(crop)))
	return encodeJPEG(out, max(p.JPEGQuality, 80))
}

// maxExact is the largest lossless picture. A photo would be larger, and there
// a JPEG shows the same.
const maxExact = 1500 << 10

// ZoomExact is Zoom without loss, to judge colors, borders and letters: a PNG
// with the pixels of the screen, each shown as a block of 1, 4 or 9. Only an
// area wider or higher than MaxWidth is scaled down.
func (p Processor) ZoomExact(img image.Image, z Area) (data []byte, mime string, err error) {
	crop, err := cut(img, z)
	if err != nil {
		return nil, "", err
	}
	scale := math.Min(3, p.fit(crop))
	if scale > 1 {
		scale = math.Floor(scale)
	}
	out := enlarge(crop, scale)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, "", fmt.Errorf("encode png: %w", err)
	}
	if buf.Len() <= maxExact {
		return buf.Bytes(), "image/png", nil
	}
	data, err = encodeJPEG(out, 92)
	return data, "image/jpeg", err
}

// fit is the scale at which a picture fills the largest size.
func (p Processor) fit(img image.Image) float64 {
	b := img.Bounds()
	return math.Min(float64(p.MaxWidth)/float64(b.Dx()), float64(p.MaxWidth)/float64(b.Dy()))
}

func enlarge(img *image.RGBA, scale float64) *image.RGBA {
	b := img.Bounds()
	return resize(img, max(1, int(math.Round(float64(b.Dx())*scale))), max(1, int(math.Round(float64(b.Dy())*scale))))
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), nil
}

// cut copies one area of the screen.
func cut(img image.Image, z Area) (*image.RGBA, error) {
	if img == nil || img.Bounds().Empty() {
		return nil, fmt.Errorf("nothing to zoom into")
	}
	b := img.Bounds()
	at := func(n, size int) int { return n * size / 1000 }
	r := image.Rect(at(z.X1, b.Dx()), at(z.Y1, b.Dy()), at(z.X2, b.Dx()), at(z.Y2, b.Dy())).Add(b.Min).Intersect(b)
	if r.Empty() {
		return nil, fmt.Errorf("the area is empty")
	}
	crop := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(crop, crop.Bounds(), img, r.Min, draw.Src)
	return crop, nil
}

// Thumb is a tiny gray copy of the screen, to tell whether a step changed
// anything. It notices a menu, a selected row or a few typed words, which the
// 64-bit signature is too coarse for.
type Thumb [thumbW * thumbH]uint8

const thumbW, thumbH = 96, 54

// NewThumb makes a Thumb.
func NewThumb(img image.Image) *Thumb {
	if img == nil || img.Bounds().Empty() {
		return nil
	}
	small := resize(img, thumbW, thumbH)
	t := new(Thumb)
	for i := range t {
		p := small.Pix[i*4:]
		t[i] = uint8((299*uint32(p[0]) + 587*uint32(p[1]) + 114*uint32(p[2])) / 1000)
	}
	return t
}

// Same reports whether two screens look alike. A clock that moves on or a
// blinking text cursor does not count as a change.
func (t *Thumb) Same(o *Thumb) bool {
	if t == nil || o == nil {
		return false
	}
	changed := 0
	for i := range t {
		if d := int(t[i]) - int(o[i]); d > 6 || d < -6 {
			if changed++; changed > 4 {
				return false
			}
		}
	}
	return true
}

func clamp(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
