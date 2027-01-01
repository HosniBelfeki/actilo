package screen

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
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

func screenWith(marks ...image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	for _, m := range marks {
		draw.Draw(img, m, image.Black, image.Point{}, draw.Src)
	}
	return img
}

// A one pixel line used to vanish or stay by luck when the picture shrank.
func TestThinLinesSurviveShrinking(t *testing.T) {
	for x := 100; x < 110; x++ {
		small := resize(screenWith(image.Rect(x, 0, x+1, 1080)), 1280, 720)
		darkest := uint8(255)
		for i := 0; i < 1280; i++ {
			darkest = min(darkest, small.Pix[small.PixOffset(i, 300)])
		}
		if darkest > 200 {
			t.Fatalf("the line at %d is gone (%d)", x, darkest)
		}
	}
}

func TestZoomShowsTheAreaAndOnlyIt(t *testing.T) {
	img := screenWith(image.Rect(960, 540, 1056, 594)) // 500,500 to 550,550 on the grid
	p := NewProcessor(1280, 75, true)
	raw, err := p.Zoom(img, NewArea(500, 500, 600, 600))
	if err != nil {
		t.Fatal(err)
	}
	got, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	b := got.Bounds()
	if b.Dx() != 576 || b.Dy() != 324 { // 192x108 pixels, three times larger
		t.Fatalf("size = %v", b)
	}
	dark := func(x, y int) bool { r, _, _, _ := got.At(x, y).RGBA(); return r < 0x4000 }
	if !dark(50, 50) || !dark(270, 150) || dark(320, 50) || dark(50, 200) {
		t.Fatal("the picture does not show the area that was asked for")
	}
}

func TestNewArea(t *testing.T) {
	for _, c := range []struct{ in, want Area }{
		{Area{100, 100, 400, 300}, Area{100, 100, 400, 300}},
		{Area{400, 300, 100, 100}, Area{100, 100, 400, 300}},
		{Area{500, 500, 510, 510}, Area{475, 475, 535, 535}},
		{Area{1000, 0, 1000, 0}, Area{940, 0, 1000, 60}},
	} {
		if got := NewArea(c.in.X1, c.in.Y1, c.in.X2, c.in.Y2); got != c.want {
			t.Errorf("%v: got %v, want %v", c.in, got, c.want)
		}
	}
}

func TestThumbNoticesWhatMatters(t *testing.T) {
	before := NewThumb(screenWith())
	for name, c := range map[string]struct {
		mark image.Rectangle
		same bool
	}{
		"text cursor":  {image.Rect(700, 400, 702, 420), true},
		"clock digits": {image.Rect(1850, 1050, 1875, 1066), true},
		"a small menu": {image.Rect(300, 300, 480, 420), false},
		"a typed word": {image.Rect(300, 300, 420, 314), false},
		"selected row": {image.Rect(200, 500, 900, 524), false},
	} {
		if got := before.Same(NewThumb(screenWith(c.mark))); got != c.same {
			t.Errorf("%s: same = %v", name, got)
		}
	}
	if before.Same(nil) {
		t.Error("an unknown screen counts as the same one")
	}
}

func TestZoomExactKeepsEveryPixel(t *testing.T) {
	img := screenWith()
	want := color.RGBA{R: 201, G: 34, B: 67, A: 255}
	img.SetRGBA(1000, 600, want) // one pixel, between white ones
	raw, mime, err := NewProcessor(1280, 75, false).ZoomExact(img, NewArea(500, 500, 600, 600))
	if err != nil || mime != "image/png" {
		t.Fatalf("%s %v", mime, err)
	}
	got, err := png.Decode(bytes.NewReader(raw))
	if err != nil || got.Bounds().Dx() != 576 {
		t.Fatalf("%v %v", got.Bounds(), err)
	}
	for y := range got.Bounds().Dy() {
		for x := range got.Bounds().Dx() {
			c := color.RGBAModel.Convert(got.At(x, y)).(color.RGBA)
			in := x/3 == 1000-960 && y/3 == 600-540
			if in && c != want || !in && c != (color.RGBA{255, 255, 255, 255}) {
				t.Fatalf("pixel %d,%d is %v", x, y, c)
			}
		}
	}

	noise := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for i := range noise.Pix {
		noise.Pix[i] = uint8(i * i >> 3)
	}
	raw, mime, err = NewProcessor(1280, 75, false).ZoomExact(noise, NewArea(0, 0, 1000, 1000))
	if err != nil || len(raw) > 2<<20 {
		t.Fatalf("a photo takes %d bytes as %s, %v", len(raw), mime, err)
	}
}
