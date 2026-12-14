package screen

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestProcessGridAndDHash(t *testing.T) {
	img1 := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	draw.Draw(img1, img1.Bounds(), &image.Uniform{C: color.RGBA{R: 20, G: 30, B: 50, A: 255}}, image.Point{}, draw.Src)
	draw.Draw(img1, image.Rect(200, 200, 700, 600), &image.Uniform{C: color.RGBA{R: 240, G: 240, B: 240, A: 255}}, image.Point{}, draw.Src)

	proc := NewProcessor(1280, 78, true)
	frame, err := proc.Process(img1)
	if err != nil {
		t.Fatalf("Process() error = %v", err)
	}
	if frame.RawWidth != 1920 || frame.ScaledWidth != 1280 || frame.ScaledHeight != 720 {
		t.Fatalf("unexpected dimensions: %+v", frame)
	}
	if len(frame.JPEG) == 0 {
		t.Fatal("expected non-empty JPEG")
	}

	px, py := MapNormalized(500, 500, 1920, 1080)
	if px < 955 || px > 965 || py < 535 || py > 545 {
		t.Fatalf("unexpected center pixel mapping: (%d,%d)", px, py)
	}

	// Identical image must have zero Hamming distance
	if d := HammingDistance(ComputeDHash(img1), frame.Signature); d != 0 {
		t.Fatalf("expected dHash distance 0 on identical content, got %d", d)
	}
}
