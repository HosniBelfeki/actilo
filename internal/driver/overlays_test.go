package driver

import (
	"context"
	"testing"
)

func TestOverlayList(t *testing.T) {
	ctx := context.Background()
	var l overlayList
	_ = l.AddOverlay(ctx, OverlayShape{ID: "a", Text: "old"})
	_ = l.AddOverlay(ctx, OverlayShape{ID: "b"})
	_ = l.AddOverlay(ctx, OverlayShape{ID: "a", Text: "new"})
	if got := l.Overlays(); len(got) != 2 || got[1].Text != "new" {
		t.Errorf("shapes = %+v", got)
	}
	_ = l.ClearOverlays(ctx, "b")
	if got := l.Overlays(); len(got) != 1 || got[0].ID != "a" {
		t.Errorf("after clearing b: %+v", got)
	}
	_ = l.ClearOverlays(ctx, "")
	if got := l.Overlays(); got == nil || len(got) != 0 {
		t.Errorf("after clearing all: %#v", got)
	}
}
