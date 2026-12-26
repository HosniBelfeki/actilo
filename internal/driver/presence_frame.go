package driver

import (
	"encoding/binary"
	"math"
	"slices"
	"time"
)

// The frame is two layers of slow liquid waves that run around the window
// the agent works in, with a light travelling along the edge. A click or a new step sends a swell
// around the border. The shape only depends on the position along the border,
// so each picture needs a small table and a lookup per pixel.

// frameDepth is how far the waves can reach into the window.
func frameDepth(scale float64) int { return int(math.Ceil(64 * scale)) }

const (
	// borderStep is the size in pixels of one entry of the border table.
	borderStep = 2
	// depthUnit is the precision of the distance to the edge, per pixel.
	depthUnit = 8
	// outside marks the pixels beyond the rounded corners. They stay empty.
	outside = 0xffff

	revealTime = 750 * time.Millisecond
	swellTime  = 1500 * time.Millisecond
	maxSwells  = 6
)

// border measures positions along the edge of the window, clockwise from the
// top left. Around a corner it follows an arc, so there is no seam.
type border struct {
	sw, sh, r float64
	total     float64
}

func newBorder(sw, sh int, scale float64) border {
	b := border{sw: float64(sw), sh: float64(sh), r: float64(frameDepth(scale))}
	b.total = 2*(b.sw-2*b.r) + 2*(b.sh-2*b.r) + 2*math.Pi*b.r
	return b
}

// at returns the position along the border closest to a point of the window.
func (b border) at(x, y float64) float64 {
	w, h, arc := b.sw-2*b.r, b.sh-2*b.r, math.Pi/2*b.r
	left, right := x < b.r, x > b.sw-b.r
	top, bottom := y < b.r, y > b.sh-b.r
	switch {
	case top && right:
		return w + b.r*math.Atan2(x-(b.sw-b.r), b.r-y)
	case bottom && right:
		return w + arc + h + b.r*math.Atan2(y-(b.sh-b.r), x-(b.sw-b.r))
	case bottom && left:
		return 2*w + 2*arc + h + b.r*math.Atan2(b.r-x, y-(b.sh-b.r))
	case top && left:
		return 2*w + 3*arc + 2*h + b.r*math.Atan2(b.r-y, b.r-x)
	}
	switch math.Min(math.Min(x, b.sw-x), math.Min(y, b.sh-y)) {
	case y:
		return x - b.r
	case b.sw - x:
		return w + arc + y - b.r
	case b.sh - y:
		return w + 2*arc + h + b.sw - b.r - x
	default:
		return 2*w + 3*arc + h + b.sh - b.r - y
	}
}

// depth is the distance to the edge of the window. In the corners it bends, so
// the waves flow around them instead of meeting at a sharp angle.
func (b border) depth(x, y float64) float64 {
	dx, dy := math.Min(x, b.sw-x), math.Min(y, b.sh-y)
	if dx >= b.r || dy >= b.r {
		return math.Min(dx, dy)
	}
	u, v := (b.r-dx)/b.r, (b.r-dy)/b.r
	return b.r * (1 - math.Sqrt(math.Sqrt(u*u*u*u+v*v*v*v)))
}

// gap is the shorter way around the border between two positions.
func (b border) gap(p, q float64) float64 {
	d := math.Mod(math.Abs(p-q), b.total)
	return math.Min(d, b.total-d)
}

// swell is a wave that runs both ways around the border from one position.
type swell struct {
	from  float64
	start time.Time
	size  float64
}

// frameLook is everything that decides one picture of the frame.
type frameLook struct {
	state  PresenceState
	t      float64 // seconds since the layer appeared
	reveal float64 // 0 to 1, the frame spreads from the badge to the top
	energy float64 // 0 to 1, how lively the waves are
	swells []swell
	now    time.Time
}

// framePalette returns the colors of the front wave, the back wave and the
// light that runs along the edge.
func framePalette(s PresenceState) (front, back, light rgb) {
	switch s {
	case PresenceBlocked:
		return rgb{251, 146, 20}, rgb{239, 68, 68}, rgb{255, 214, 120}
	case PresenceDryRun:
		return rgb{139, 92, 246}, rgb{56, 132, 255}, rgb{216, 200, 255}
	case PresenceStopped:
		return rgb{148, 158, 174}, rgb{120, 130, 146}, rgb{225, 230, 238}
	default:
		return rgb{158, 220, 24}, rgb{16, 190, 130}, rgb{226, 255, 120}
	}
}

func mix(a, b rgb, t float64) rgb {
	return rgb{a.r + (b.r-a.r)*t, a.g + (b.g-a.g)*t, a.b + (b.b-a.b)*t}
}

func smooth(v float64) float64 {
	v = clamp01(v)
	return v * v * (3 - 2*v)
}

// borderRow is what all pixels at one position along the border share.
type borderRow struct {
	front, back uint32 // 256 / reach of each wave, in 16.16 per depth unit
	line        uint32 // opacity of the edge line, 0 to 256
	open        uint32 // how far the frame has spread here, 0 to 256
	fc, bc, lc  uint64 // colors, see lanes
}

// waveShade is the opacity of a wave by depth: 256 entries reach its crest.
var waveShade = func() (t [320]uint32) {
	for i := range t {
		u := float64(i) / 256
		body := 0.6*math.Exp(-3.4*u) + 0.07
		crest := 0.3 * math.Exp(-math.Pow((u-0.94)/0.04, 2))
		t[i] = uint32(256 * (body + crest) * (1 - smooth((u-0.96)/0.07)))
	}
	return t
}()

// strip is one side of the frame. Pixels next to each other that show the same
// are one run, and a row that equals the one above it is only copied.
type strip struct {
	width int
	runs  []run
	rows  []stripRow
}

type run struct {
	place uint32 // depth in the high half, border position in the low half
	n     uint32
}

type stripRow struct {
	copyAbove  bool
	first, end int // of its runs
}

func newStrip(width int, pixels []uint32) strip {
	st := strip{width: width}
	for at := 0; at < len(pixels); at += width {
		row := pixels[at : at+width]
		if at > 0 && slices.Equal(row, pixels[at-width:at]) {
			st.rows = append(st.rows, stripRow{copyAbove: true})
			continue
		}
		first := len(st.runs)
		for i, p := range row {
			if i > 0 && row[i-1] == p {
				st.runs[len(st.runs)-1].n++
			} else {
				st.runs = append(st.runs, run{p, 1})
			}
		}
		st.rows = append(st.rows, stripRow{first: first, end: len(st.runs)})
	}
	return st
}

// liquidFrame paints the frame. It keeps the distance to the edge and the
// position along the border of every pixel.
type liquidFrame struct {
	border border
	scale  float64
	rows   []borderRow
	strips [4]strip

	reach, lastReach uint32 // deepest wave of this picture and the last
}

// newLiquidFrame prepares a frame for a window of sw by sh pixels whose corners
// are rounded by radius.
func newLiquidFrame(sw, sh int, scale, radius float64) *liquidFrame {
	f := &liquidFrame{border: newBorder(sw, sh, scale), scale: scale}
	f.reach = outside - 1 // the first picture replaces all of an older one
	f.rows = make([]borderRow, int(f.border.total/borderStep)+1)
	for i, s := range frameStrips(sw, sh, scale) {
		px := make([]uint32, 0, (s[2]-s[0])*(s[3]-s[1]))
		for y := s[1]; y < s[3]; y++ {
			for x := s[0]; x < s[2]; x++ {
				cx, cy := float64(x)+0.5, float64(y)+0.5
				d := math.Max(0, f.border.depth(cx, cy))
				at := min(len(f.rows)-1, max(0, int(f.border.at(cx, cy)/borderStep)))
				depth := uint32(d * depthUnit)
				if radius > 0 && roundRect(cx, cy, 0, 0, float64(sw), float64(sh), radius) > 0.5 {
					depth = outside
				}
				px = append(px, depth<<16|uint32(at))
			}
		}
		f.strips[i] = newStrip(s[2]-s[0], px)
	}
	return f
}

// update computes the waves for one moment.
func (f *liquidFrame) update(look frameLook) {
	front, back, light := framePalette(look.state)
	b, t := f.border, look.t
	badge := b.at(b.sw/2, b.sh)
	// Whole numbers of waves fit around the window, so the ends always meet.
	turn := 2 * math.Pi / b.total
	n := func(length float64) float64 { return math.Max(1, math.Round(b.total/(length*f.scale))) * turn }
	k1, k2, k3, k4 := n(430), n(270), n(620), n(340)
	run := math.Mod(t*520*f.scale, b.total)
	limit := float64(frameDepth(f.scale)) - 2

	deepest := 0.0
	for i := range f.rows {
		s := (float64(i) + 0.5) * borderStep
		// The frame spreads from the badge along both sides to the top.
		open := smooth((look.reveal*(b.total/2+260*f.scale) - b.gap(s, badge)) / (260 * f.scale))

		// Two lights on opposite sides, each with a tail behind it.
		glint := 0.0
		for _, head := range [2]float64{run, run + b.total/2} {
			behind := math.Mod(head-s+2*b.total, b.total) / f.scale
			glint = math.Max(glint, math.Max(math.Exp(-behind/190), math.Exp(-(b.total/f.scale-behind)/14)))
		}
		glint *= look.energy

		lift := 0.0
		for _, w := range look.swells {
			age := look.now.Sub(w.start).Seconds() / swellTime.Seconds()
			if age < 0 || age >= 1 {
				continue
			}
			dist := (b.gap(s, w.from) - age*1500*f.scale) / (95 * f.scale)
			lift += w.size * math.Exp(-dist*dist) * (1 - age) * smooth(age*9)
		}
		lift = math.Min(lift, 1.2)

		calm := 0.4 + 0.6*look.energy
		h1 := 21 + calm*(7*math.Sin(k1*s-1.9*t)+5*math.Sin(k2*s+1.3*t+1)) + 8*glint + 25*lift
		h2 := 30 + calm*(9*math.Sin(k3*s+1.1*t+2)+6*math.Sin(k4*s-1.6*t)) + 5*glint + 26*lift
		reach := func(h float64) uint32 {
			px := h * f.scale * open
			// A high wave flattens softly before the end of the strip.
			if knee := 0.7 * limit; px > knee {
				px = knee + (limit-knee)*math.Tanh((px-knee)/(limit-knee))
			}
			deepest = math.Max(deepest, px)
			if px < 0.5 {
				return math.MaxUint32
			}
			return uint32(256 * 65536 / (px * depthUnit))
		}
		hue := 0.5 + 0.5*math.Sin(2*turn*s-0.7*t)
		bright := clamp01(0.5*glint + 0.45*lift)
		f.rows[i] = borderRow{
			front: reach(h1), back: reach(h2),
			line: uint32(256 * open * (0.78 + 0.22*glint)),
			open: uint32(256 * open),
			fc:   lanes(mix(mix(front, back, 0.35*hue), light, bright)),
			bc:   lanes(mix(back, front, 0.35*(1-hue))),
			lc:   lanes(mix(mix(front, light, 0.35), paperColor, 0.75*glint)),
		}
	}
	// The shade of a wave ends a quarter behind its crest at the latest.
	f.lastReach, f.reach = f.reach, uint32(deepest*depthUnit*1.25)+1
}

// lanes packs an opaque color as four 16-bit numbers, so that one
// multiplication applies an opacity of up to 256 to all of them.
func lanes(c rgb) uint64 {
	return uint64(c.b) | uint64(c.g)<<16 | uint64(c.r)<<32 | 255<<48
}

// paint draws one of the four strips. pix holds what it drew last time.
func (f *liquidFrame) paint(side int, pix []byte) {
	edge := uint32(3 * f.scale * depthUnit)
	// Deeper pixels were empty in the last picture and stay empty.
	deepest := max(f.reach, f.lastReach, edge+depthUnit)
	st := &f.strips[side]
	stride := st.width * 4
	for y, line := range st.rows {
		out := pix[y*stride : (y+1)*stride]
		if line.copyAbove {
			copy(out, pix[(y-1)*stride:])
			continue
		}
		for _, r := range st.runs[line.first:line.end] {
			cells := out[:r.n*4]
			out = out[r.n*4:]
			if r.place>>16 > deepest {
				continue
			}
			v := f.color(r.place, edge)
			for ; len(cells) >= 4; cells = cells[4:] {
				binary.LittleEndian.PutUint32(cells, v)
			}
		}
	}
}

// color is what one place of the frame shows. edge is the depth of the line.
func (f *liquidFrame) color(place, edge uint32) uint32 {
	d := place >> 16
	row := &f.rows[place&0xffff]
	var a0, a1, a2 uint32
	if u := uint64(d) * uint64(row.front) >> 16; u < uint64(len(waveShade)) {
		a1 = waveShade[u] * row.open >> 8
	}
	if u := uint64(d) * uint64(row.back) >> 16; u < uint64(len(waveShade)) {
		a2 = waveShade[u] * row.open >> 8 * 150 >> 8
	}
	if d < edge+depthUnit {
		a0 = row.line * min(depthUnit, edge+depthUnit-d) / depthUnit
	}
	// Back wave, front wave, then the edge line, each over the last.
	w1 := (256 - a0) * a1 >> 8
	w2 := (256 - a0) * (256 - a1) >> 8 * a2 >> 8
	v := (row.lc*uint64(a0) + row.fc*uint64(w1) + row.bc*uint64(w2)) >> 8
	return uint32(v&0xff | v>>8&0xff00 | v>>16&0xff0000 | v>>24&0xff000000)
}

// splashBox is the side of the square that a click splash is painted in.
func splashBox(scale float64) int { return int(math.Ceil(300 * scale)) }

// paintSplash draws the rings a click sends out, like a drop in water.
func paintSplash(c *canvas, state PresenceState, scale, phase float64) {
	c.clear()
	front, _, light := framePalette(state)
	mid := float64(c.w) / 2
	for ring := range 3 {
		p := (phase - 0.16*float64(ring)) / (1 - 0.16*float64(ring))
		if p <= 0 || p >= 1 {
			continue
		}
		ease := 1 - math.Pow(1-p, 3)
		r := (6 + (128-24*float64(ring))*ease) * scale
		width := (4.5 + 4*ease) * scale
		power := (0.85 - 0.22*float64(ring)) * (1 - p) * (1 - p)
		for y := range c.h {
			dy := float64(y) + 0.5 - mid
			for x := range c.w {
				dx := float64(x) + 0.5 - mid
				d := (math.Sqrt(dx*dx+dy*dy) - r) / width
				if d < -2.2 || d > 1 {
					continue
				}
				// A sharp front with a soft slope behind it.
				if d < 0 {
					d /= 2.2
				}
				v := (1 - d*d) * (1 - d*d)
				c.over(x, y, front, 0.8*power*v)
				c.over(x, y, light, power*v*v*v*v)
			}
		}
	}
}

// paintBars draws the small moving bars of the badge, which sit on the ink of
// the badge between x1 and x2.
func paintBars(c *canvas, state PresenceState, scale, x1, t, energy float64) {
	line, _ := presenceColor(state)
	mid := float64(c.h) / 2
	x2 := x1 + badgeBars*scale
	for y := int(mid - 9*scale); y < int(mid+9*scale); y++ {
		for x := int(x1) - 1; x < int(x2)+1; x++ {
			p := c.pix[(y*c.w+x)*4:][:4]
			p[0], p[1], p[2], p[3] = uint8(inkColor.b), uint8(inkColor.g), uint8(inkColor.r), 255
		}
	}
	for i := range 4 {
		wave := 0.5 + 0.5*math.Sin(t*(5.2+0.9*float64(i))+1.7*float64(i))
		half := (2 + 5.2*wave*energy) * scale
		left := x1 + 5*float64(i)*scale
		c.shade(int(left)-1, int(mid-9*scale), int(left+3*scale)+2, int(mid+9*scale), line, func(x, y float64) float64 {
			return cover(roundRect(x, y, left, mid-half, left+2.8*scale, mid+half, 1.4*scale))
		})
	}
}
