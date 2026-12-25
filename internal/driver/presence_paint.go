package driver

import (
	"math"
	"time"
)

// The presence layer is painted in plain Go from distance functions, which
// gives smooth edges at any display scale without a graphics library.

type rgb struct{ r, g, b float64 }

var (
	inkColor   = rgb{14, 16, 20}
	paperColor = rgb{255, 255, 255}
	mutedColor = rgb{178, 184, 194}
)

// presenceColor returns the main color of a state and a deeper one for the
// glow, which stays visible on white windows.
func presenceColor(s PresenceState) (line, glow rgb) {
	switch s {
	case PresenceBlocked:
		return rgb{245, 165, 36}, rgb{217, 119, 6}
	case PresenceDryRun:
		return rgb{167, 139, 250}, rgb{124, 58, 237}
	case PresenceStopped:
		return rgb{214, 220, 230}, rgb{120, 130, 146}
	default:
		return rgb{197, 242, 58}, rgb{134, 188, 20}
	}
}

// canvas is a premultiplied BGRA picture, the format Windows composes.
type canvas struct {
	pix  []byte
	w, h int
}

func (c *canvas) clear() { clear(c.pix) }

// over blends a color with opacity a (0 to 1) over one pixel.
func (c *canvas) over(x, y int, col rgb, a float64) {
	if a <= 0.002 || x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	a = math.Min(a, 1)
	p := c.pix[(y*c.w+x)*4:][:4]
	keep := 1 - a
	p[0] = uint8(col.b*a + float64(p[0])*keep + 0.5)
	p[1] = uint8(col.g*a + float64(p[1])*keep + 0.5)
	p[2] = uint8(col.r*a + float64(p[2])*keep + 0.5)
	p[3] = uint8(255*a + float64(p[3])*keep + 0.5)
}

// shade blends col over the box, with the opacity fn gives for each pixel
// center.
func (c *canvas) shade(x1, y1, x2, y2 int, col rgb, fn func(x, y float64) float64) {
	for y := max(0, y1); y < min(c.h, y2); y++ {
		for x := max(0, x1); x < min(c.w, x2); x++ {
			c.over(x, y, col, fn(float64(x)+0.5, float64(y)+0.5))
		}
	}
}

// cover turns a signed distance into the coverage of a smooth edge.
func cover(d float64) float64 { return clamp01(0.5 - d) }

// falloff is a soft glow that fades over about size pixels outside a shape.
func falloff(d, size float64) float64 {
	if d <= 0 {
		return 1
	}
	return math.Exp(-(d * d) / (size * size))
}

// roundRect is the signed distance to a rounded rectangle.
func roundRect(x, y, x1, y1, x2, y2, r float64) float64 {
	qx := math.Abs(x-(x1+x2)/2) - (x2-x1)/2 + r
	qy := math.Abs(y-(y1+y2)/2) - (y2-y1)/2 + r
	return math.Min(math.Max(qx, qy), 0) + math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) - r
}

// arrowShape is the pointer of the Actilo logo. The tip of the finished
// arrow, with its rounded outline, is at the origin.
var arrowShape = [][2]float64{{4.5, 8}, {4.5, 52}, {14.7, 43.3}, {22, 58.8}, {29.8, 55.4}, {22.8, 40.1}, {36.3, 40.1}}

const arrowRound = 4.5

// polygon is the signed distance to a closed polygon.
func polygon(x, y float64, pts [][2]float64) float64 {
	best := math.Inf(1)
	inside := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		ax, ay, bx, by := pts[i][0], pts[i][1], pts[j][0], pts[j][1]
		ex, ey, wx, wy := bx-ax, by-ay, x-ax, y-ay
		t := clamp01((wx*ex + wy*ey) / (ex*ex + ey*ey))
		best = math.Min(best, math.Hypot(wx-ex*t, wy-ey*t))
		if (ay > y) != (by > y) && x < (bx-ax)*(y-ay)/(by-ay)+ax {
			inside = !inside
		}
	}
	if inside {
		return -best
	}
	return best
}

// cursorBox is the side of the square the agent's cursor is painted in. The
// tip is in its center, which leaves room for the tail.
func cursorBox(scale float64) int { return int(math.Ceil(112 * scale)) }

// paintCursor draws the agent's cursor. press runs from 0 to 1 after a click,
// and is negative when there is none. (tx, ty) is the vector of the light tail
// the cursor leaves behind while it glides.
func paintCursor(c *canvas, state PresenceState, scale, press, tx, ty float64) {
	c.clear()
	line, glow := presenceColor(state)
	mid := float64(c.w) / 2
	k := 0.56 * scale

	if press >= 0 {
		// A click presses the arrow in and lets it spring back.
		k *= 1 - 0.24*math.Exp(-5*press)*math.Cos(9*press)*math.Min(1, press*14)
	}
	if length := math.Hypot(tx, ty); length > 4 {
		c.shade(0, 0, c.w, c.h, line, func(x, y float64) float64 {
			dx, dy := x-mid-7*scale, y-mid-9*scale
			along := clamp01((dx*tx + dy*ty) / (length * length))
			d := math.Hypot(dx-tx*along, dy-ty*along) - (7*(1-along)+1)*scale
			return 0.6 * (1 - along) * (1 - along) * falloff(d, 4*scale)
		})
	}

	dist := func(x, y float64) float64 {
		return (polygon((x-mid)/k, (y-mid)/k, arrowShape) - arrowRound) * k
	}
	c.shade(0, 0, c.w, c.h, glow, func(x, y float64) float64 { return 0.5 * falloff(dist(x, y), 9*scale) })
	c.shade(0, 0, c.w, c.h, inkColor, func(x, y float64) float64 { return cover(dist(x, y) - 2*scale) })
	c.shade(0, 0, c.w, c.h, line, func(x, y float64) float64 { return cover(dist(x, y)) })
	c.shade(0, 0, c.w, c.h, paperColor, func(x, y float64) float64 {
		// Light falls on the left side, as on the logo.
		return 0.38 * cover(dist(x, y)+1) * clamp01(1-(x-mid)/(16*scale))
	})
}

// frameStrips cuts the border of the screen into four strips. Four small
// windows cost far less to animate than one that covers the whole screen, and
// Windows does not mistake them for a full-screen app.
func frameStrips(sw, sh int, scale float64) [4][4]int {
	d := frameDepth(scale)
	return [4][4]int{
		{0, 0, sw, d},
		{0, sh - d, sw, sh},
		{0, d, d, sh - d},
		{sw - d, d, sw, sh - d},
	}
}

const targetMargin = 14

// paintTarget outlines the control the agent is about to use. The control
// fills the canvas except for a margin of targetMargin on each side.
func paintTarget(c *canvas, state PresenceState, scale float64) {
	c.clear()
	line, glow := presenceColor(state)
	m := targetMargin*scale - 4*scale
	w, h := float64(c.w), float64(c.h)
	dist := func(x, y float64) float64 { return roundRect(x, y, m, m, w-m, h-m, 8*scale) }
	c.shade(0, 0, c.w, c.h, glow, func(x, y float64) float64 {
		d := dist(x, y)
		if d < 0 {
			return 0.08
		}
		return 0.45 * falloff(d, 6*scale)
	})
	c.shade(0, 0, c.w, c.h, inkColor, func(x, y float64) float64 { return 0.55 * cover(math.Abs(dist(x, y))-2.2*scale) })
	c.shade(0, 0, c.w, c.h, line, func(x, y float64) float64 { return cover(math.Abs(dist(x, y)) - 1.2*scale) })
}

// textRun is one piece of text of the badge.
type textRun struct {
	text  string
	bold  bool
	small bool
	color rgb
	key   bool // drawn as a key of the keyboard
	gap   int  // space before it
}

// badgeRuns lists what the badge says, from left to right.
func badgeRuns(v PresenceView) []textRun {
	runs := []textRun{{text: v.title(), bold: true, color: paperColor}}
	if v.Caption != "" {
		runs = append(runs, textRun{text: v.Caption, color: mutedColor, gap: 10})
	}
	if v.State != PresenceStopped {
		runs = append(runs,
			textRun{text: "Esc", small: true, key: true, color: paperColor, gap: 18},
			textRun{text: "Esc", small: true, key: true, color: paperColor, gap: 5},
			textRun{text: "to stop", small: true, color: mutedColor, gap: 8})
	}
	return runs
}

const (
	badgeHeight = 42
	badgeShadow = 16 // room around the badge for its shadow
	badgePad    = 18
	badgeBars   = 18
	badgeDotGap = 11
	keyPad      = 7
)

// placeRuns gives the left edge of each run and the full width of the badge,
// both without the shadow margin. width measures one run.
func placeRuns(runs []textRun, scale float64, width func(textRun) int) (lefts []int, total int) {
	s := func(v int) int { return int(math.Round(float64(v) * scale)) }
	x := s(badgePad) + s(badgeBars) + s(badgeDotGap)
	for _, r := range runs {
		x += s(r.gap)
		if r.key {
			x += s(keyPad)
		}
		lefts = append(lefts, x)
		x += width(r)
		if r.key {
			x += s(keyPad)
		}
	}
	return lefts, x + s(badgePad)
}

// paintBadge draws the badge without its text and its moving bars.
func paintBadge(c *canvas, state PresenceState, scale float64, runs []textRun, lefts []int, width func(textRun) int) {
	c.clear()
	line, _ := presenceColor(state)
	m := badgeShadow * scale
	w, h := float64(c.w), float64(c.h)
	mid := h / 2
	dist := func(x, y float64) float64 { return roundRect(x, y, m, m, w-m, h-m, badgeHeight*scale/2) }
	c.shade(0, 0, c.w, c.h, rgb{}, func(x, y float64) float64 { return 0.34 * falloff(dist(x, y-3*scale), 9*scale) })
	c.shade(0, 0, c.w, c.h, inkColor, func(x, y float64) float64 { return 0.97 * cover(dist(x, y)) })
	c.shade(0, 0, c.w, c.h, line, func(x, y float64) float64 { return 0.75 * cover(math.Abs(dist(x, y)+0.7*scale)-0.7*scale) })

	for i, r := range runs {
		if !r.key {
			continue
		}
		x1 := m + float64(lefts[i]) - keyPad*scale
		x2 := m + float64(lefts[i]+width(r)) + keyPad*scale
		key := func(x, y float64) float64 {
			return roundRect(x, y, x1, mid-10*scale, x2, mid+10*scale, 5*scale)
		}
		c.shade(int(x1)-2, 0, int(x2)+2, c.h, paperColor, func(x, y float64) float64 {
			return math.Max(0.1*cover(key(x, y)), 0.34*cover(math.Abs(key(x, y)+0.5*scale)-0.5*scale))
		})
	}
}

// splashPhase returns how far the splash of a click has run, or -1 without one.
func splashPhase(now, clickedAt time.Time) float64 {
	if clickedAt.IsZero() || now.Before(clickedAt) {
		return -1
	}
	p := float64(now.Sub(clickedAt)) / float64(splashTime)
	if p >= 1 {
		return -1
	}
	return p
}
