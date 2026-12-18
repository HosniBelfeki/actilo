package driver

import "testing"

func TestPlaceLabelAvoidsOverlapAndEdges(t *testing.T) {
	var placed [][4]int
	for i := 0; i < 4; i++ {
		b := placeLabel(500, 300, 200, 30, 1920, 1080, placed)
		if overlapsAny(b, placed) {
			t.Fatalf("label %d overlaps: %v in %v", i, b, placed)
		}
		placed = append(placed, b)
	}
	top := placeLabel(10, 5, 300, 30, 1920, 1080, nil)
	if top[0] < 0 || top[1] < 0 {
		t.Fatalf("label left the screen: %v", top)
	}
	right := placeLabel(1915, 500, 300, 30, 1920, 1080, nil)
	if right[2] > 1920 {
		t.Fatalf("label left the screen: %v", right)
	}
}
