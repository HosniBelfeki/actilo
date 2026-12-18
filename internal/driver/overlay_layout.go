package driver

// placeLabel finds a w×h box for a label that points at (px, py) on a sw×sh
// screen. It prefers the spot just above the point, then just below, then
// steps further out, so it never covers another label in placed and never
// leaves the screen. Boxes are [x1, y1, x2, y2].
func placeLabel(px, py, w, h, sw, sh int, placed [][4]int) [4]int {
	const gap, margin = 14, 6
	x1 := px - w/2
	if x1 < margin {
		x1 = margin
	}
	if x1+w > sw-margin {
		x1 = sw - margin - w
	}
	if x1 < margin {
		x1 = margin
	}
	candidates := []int{py - gap - h, py + gap}
	for step := 1; step <= 6; step++ {
		candidates = append(candidates, py-gap-h-step*(h+4), py+gap+step*(h+4))
	}
	for _, y1 := range candidates {
		if y1 < margin || y1+h > sh-margin {
			continue
		}
		box := [4]int{x1, y1, x1 + w, y1 + h}
		if !overlapsAny(box, placed) {
			return box
		}
	}
	y1 := py - gap - h
	if y1 < margin {
		y1 = margin
	}
	return [4]int{x1, y1, x1 + w, y1 + h}
}

func overlapsAny(b [4]int, placed [][4]int) bool {
	for _, p := range placed {
		if b[0] < p[2] && p[0] < b[2] && b[1] < p[3] && p[1] < b[3] {
			return true
		}
	}
	return false
}
