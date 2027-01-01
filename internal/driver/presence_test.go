package driver

import (
	"image"
	"math"
	"testing"
	"time"
)

func TestGlideStartsAndEndsOnItsPoints(t *testing.T) {
	now := time.Now()
	g := newGlide(100, 200, 900, 600, now, false)
	if x, y := g.at(now); x != 100 || y != 200 {
		t.Errorf("start = %v,%v", x, y)
	}
	if g.dur <= 0 || g.dur > 360*time.Millisecond {
		t.Errorf("duration = %v, want a short glide", g.dur)
	}
	for _, at := range []time.Duration{g.dur, time.Hour} {
		if x, y := g.at(now.Add(at)); x != 900 || y != 600 {
			t.Errorf("after %v = %v,%v", at, x, y)
		}
	}
	// The arc stays close to the straight line.
	for d := time.Duration(0); d < g.dur; d += 5 * time.Millisecond {
		x, y := g.at(now.Add(d))
		off := math.Abs((x-100)*400-(y-200)*800) / math.Hypot(800, 400)
		if off > 61 {
			t.Fatalf("%v from the line after %v", off, d)
		}
	}
	if r := newGlide(0, 0, 900, 600, now, true); r.dur != 0 {
		t.Errorf("a glide takes %v with animations off", r.dur)
	}
}

func TestPresenceHidesByItself(t *testing.T) {
	shown := time.Now()
	idle := shown.Add(time.Second)
	for _, tc := range []struct {
		name   string
		now    time.Time
		active bool
		want   float64
	}{
		{"just shown", shown, true, 0},
		{"working for an hour", shown.Add(time.Hour), true, 1},
		{"between two calls", idle.Add(presenceLinger - time.Millisecond), false, 1},
		{"forgotten", idle.Add(presenceLinger + presenceFade), false, 0},
	} {
		if got := presenceAlpha(tc.now, shown, idle, tc.active); got != tc.want {
			t.Errorf("%s: alpha = %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := presenceAlpha(time.Now(), time.Time{}, time.Time{}, true); got != 0 {
		t.Errorf("alpha before the first update = %v", got)
	}
}

func TestFrameStripsCoverTheBorderOnce(t *testing.T) {
	const sw, sh = 640, 400
	seen := make([]int, sw*sh)
	for _, b := range frameStrips(sw, sh, 1) {
		for y := b[1]; y < b[3]; y++ {
			for x := b[0]; x < b[2]; x++ {
				seen[y*sw+x]++
			}
		}
	}
	depth := frameDepth(1)
	for y := range sh {
		for x := range sw {
			want := 0
			if x < depth || y < depth || x >= sw-depth || y >= sh-depth {
				want = 1
			}
			if seen[y*sw+x] != want {
				t.Fatalf("pixel %d,%d is drawn %d times, want %d", x, y, seen[y*sw+x], want)
			}
		}
	}
}

func TestCursorPointsAtItsCenter(t *testing.T) {
	n := cursorBox(1)
	c := &canvas{pix: make([]byte, n*n*4), w: n, h: n}
	paintCursor(c, PresenceWorking, 1, -1, 0, 0)
	opaque := func(x, y int) bool { return c.pix[(y*n+x)*4+3] > 250 }
	mid := n / 2
	if !opaque(mid+4, mid+6) {
		t.Error("the arrow is missing below and right of its tip")
	}
	if opaque(mid-6, mid-6) {
		t.Error("the arrow reaches above and left of its tip")
	}
	// Windows needs premultiplied colors: none may exceed its opacity.
	for i := 0; i < len(c.pix); i += 4 {
		if a := c.pix[i+3]; c.pix[i] > a || c.pix[i+1] > a || c.pix[i+2] > a {
			t.Fatalf("pixel %d is not premultiplied: %v", i/4, c.pix[i:i+4])
		}
	}
}

func TestBadgeSaysHowToStop(t *testing.T) {
	keys := func(v PresenceView) (n int) {
		for _, r := range badgeRuns(v) {
			if r.key {
				n++
			}
		}
		return n
	}
	if n := keys(PresenceView{Agent: "Codex", State: PresenceWorking, Caption: "Typing"}); n != 2 {
		t.Errorf("working badge shows %d keys, want Esc Esc", n)
	}
	if n := keys(PresenceView{State: PresenceStopped}); n != 0 {
		t.Errorf("stopped badge shows %d keys", n)
	}
	lefts, total := placeRuns(badgeRuns(PresenceView{Agent: "Codex", Caption: "Typing"}), 1, func(r textRun) int { return 8 * len(r.text) })
	for i := 1; i < len(lefts); i++ {
		if lefts[i] <= lefts[i-1] || lefts[i] >= total {
			t.Errorf("text runs overlap: %v of %d", lefts, total)
		}
	}
}

func TestBorderHasNoSeam(t *testing.T) {
	const sw, sh = 800, 600
	b := newBorder(sw, sh, 1)
	inner := 20.0 // walk around the screen, 20 pixels from its edge
	last, sum := b.at(inner, inner), 0.0
	step := func(x, y float64) {
		s := b.at(x, y)
		if d := b.gap(s, last); d > 8 {
			t.Fatalf("the border jumps by %.1f at %v,%v", d, x, y)
		} else {
			sum += d
		}
		last = s
	}
	for x := inner; x <= sw-inner; x++ {
		step(x, inner)
	}
	for y := inner; y <= sh-inner; y++ {
		step(sw-inner, y)
	}
	for x := sw - inner; x >= inner; x-- {
		step(x, sh-inner)
	}
	for y := sh - inner; y >= inner; y-- {
		step(inner, y)
	}
	if math.Abs(sum-b.total) > 2 {
		t.Errorf("one turn measures %.1f, want %.1f", sum, b.total)
	}
}

func TestFrameSpreadsMovesAndReactsToAClick(t *testing.T) {
	const sw, sh = 800, 600
	f := newLiquidFrame(sw, sh, 1, 0)
	now := time.Now()
	strips := frameStrips(sw, sh, 1)
	// light sums the opacity of the top strip.
	paint := func(l frameLook) (pix []byte, light int) {
		l.state, l.now = PresenceWorking, now
		f.update(l)
		pix = make([]byte, 4*(strips[0][2]-strips[0][0])*(strips[0][3]-strips[0][1]))
		f.paint(0, pix)
		for i := 0; i < len(pix); i += 4 {
			a := pix[i+3]
			if pix[i] > a || pix[i+1] > a || pix[i+2] > a {
				t.Fatalf("pixel %d is not premultiplied: %v", i/4, pix[i:i+4])
			}
			light += int(a)
		}
		return pix, light
	}
	if _, light := paint(frameLook{reveal: 0.2, energy: 1}); light != 0 {
		t.Error("the top is lit before the frame has spread to it")
	}
	still, calm := paint(frameLook{reveal: 1, energy: 1})
	if moved, _ := paint(frameLook{reveal: 1, energy: 1, t: 0.5}); string(moved) == string(still) {
		t.Error("the waves do not move")
	}
	click := swell{from: f.border.at(400, 0), start: now.Add(-200 * time.Millisecond), size: 1}
	if _, light := paint(frameLook{reveal: 1, energy: 1, swells: []swell{click}}); light <= calm {
		t.Error("a click sends no swell around the frame")
	}
}

func BenchmarkFrame(b *testing.B) {
	f := newLiquidFrame(1920, 1080, 1, 0)
	var pix [4][]byte
	for i, s := range frameStrips(1920, 1080, 1) {
		pix[i] = make([]byte, 4*(s[2]-s[0])*(s[3]-s[1]))
	}
	for i := range b.N {
		f.update(frameLook{state: PresenceWorking, reveal: 1, energy: 1, t: float64(i) / 60})
		for j := range pix {
			f.paint(j, pix[j])
		}
	}
}

func TestFrameLeavesRoundedCornersFree(t *testing.T) {
	f := newLiquidFrame(800, 600, 1, 10)
	f.update(frameLook{state: PresenceWorking, reveal: 1, energy: 1})
	b := frameStrips(800, 600, 1)[0]
	pix := make([]byte, 4*(b[2]-b[0])*(b[3]-b[1]))
	f.paint(0, pix)
	if pix[3] != 0 || pix[len(pix[:800*4])-1] != 0 {
		t.Error("the frame sticks out of the rounded corners")
	}
	if pix[400*4+3] < 200 {
		t.Error("the edge between the corners is not drawn")
	}
}

func TestBadgeStaysClearOfSmallWindows(t *testing.T) {
	area := image.Rect(0, 0, 1920, 1040)
	big, small := image.Rect(40, 60, 1180, 920), image.Rect(60, 60, 460, 640)
	if at := placeBadge(big, area, 500, 74, 1.25); at.Y+74 > big.Max.Y || at.Y < big.Min.Y {
		t.Errorf("badge at %v, want it inside the large window", at)
	}
	if at := placeBadge(small, area, 500, 74, 1.25); at.Y < small.Max.Y-20 || at.X < 0 {
		t.Errorf("badge at %v, want it below the small window", at)
	}
	// Without room below, it stays on the screen.
	if at := placeBadge(image.Rect(1700, 500, 1920, 1040), area, 500, 74, 1.25); at.Y+74 > 1040 || at.X+500 > 1920 {
		t.Errorf("badge at %v leaves the screen", at)
	}
}

func TestBadgeSaysWhoseTurnItIs(t *testing.T) {
	runs := badgeRuns(PresenceView{Agent: "Claude Code", State: PresenceWaiting})
	if runs[0].text != "Your turn. Claude Code goes on when you stop" || runs[len(runs)-1].text != "to stop" {
		t.Fatalf("%+v", runs)
	}
}
