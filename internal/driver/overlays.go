package driver

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// overlayList keeps the shapes that the dashboard draws, for drivers that do
// not draw on the screen themselves.
type overlayList struct {
	mu     sync.RWMutex
	shapes []OverlayShape
}

// AddOverlay registers a HUD overlay shape for live streaming.
func (l *overlayList) AddOverlay(_ context.Context, shape OverlayShape) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	shape.CreatedAt = time.Now()
	if shape.ID != "" {
		l.shapes = slices.DeleteFunc(l.shapes, func(o OverlayShape) bool { return o.ID == shape.ID })
	}
	l.shapes = append(l.shapes, shape)
	return nil
}

// ClearOverlays clears one or all overlay shapes.
func (l *overlayList) ClearOverlays(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.TrimSpace(id) == "" {
		l.shapes = nil
		return nil
	}
	l.shapes = slices.DeleteFunc(l.shapes, func(o OverlayShape) bool { return o.ID == id })
	return nil
}

// Overlays returns active HUD overlay shapes.
func (l *overlayList) Overlays() []OverlayShape {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return append([]OverlayShape{}, l.shapes...)
}
