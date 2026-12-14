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
		work = resizeBilinear(img, scaledW, scaledH)
	} else {
		work = image.NewRGBA(image.Rect(0, 0, rawW, rawH))
		draw.Draw(work, work.Bounds(), img, bounds.Min, draw.Src)
	}

	// Compute perceptual hash BEFORE adding grid lines so grid never skews diff.
	sig := ComputeDHash(work)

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

func resizeBilinear(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, scaledMax(dstH, 1)))

	// Fast path for *image.RGBA (Windows BitBlt & MockDriver) — avoids interface boxing per pixel.
	if rgba, ok := src.(*image.RGBA); ok {
		srcPix := rgba.Pix
		srcStride := rgba.Stride
		dstPix := dst.Pix
		dstStride := dst.Stride
		for y := 0; y < dstH; y++ {
			sy := (y * srcH) / dstH
			if sy >= srcH {
				sy = srcH - 1
			}
			srcRow := (sb.Min.Y-rgba.Rect.Min.Y+sy)*srcStride + (sb.Min.X-rgba.Rect.Min.X)*4
			dstRow := y * dstStride
			for x := 0; x < dstW; x++ {
				sx := (x * srcW) / dstW
				if sx >= srcW {
					sx = srcW - 1
				}
				si := srcRow + sx*4
				di := dstRow + x*4
				dstPix[di+0] = srcPix[si+0]
				dstPix[di+1] = srcPix[si+1]
				dstPix[di+2] = srcPix[si+2]
				dstPix[di+3] = 255
			}
		}
		return dst
	}

	xRatio := float64(srcW) / float64(dstW)
	yRatio := float64(srcH) / float64(dstH)
	for y := 0; y < dstH; y++ {
		sy := int(float64(y) * yRatio)
		if sy >= srcH {
			sy = srcH - 1
		}
		for x := 0; x < dstW; x++ {
			sx := int(float64(x) * xRatio)
			if sx >= srcW {
				sx = srcW - 1
			}
			dst.Set(x, y, src.At(sb.Min.X+sx, sb.Min.Y+sy))
		}
	}
	return dst
}

func scaledMax(a, b int) int {
	if a > b {
		return a
	}
	return b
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
