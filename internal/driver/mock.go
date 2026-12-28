package driver

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"sync"
	"time"
)

// MockDriver provides a stateful, visually rendered 1280x720 virtual desktop
// with interactive controls (Chart Editor, Appearance Dark Mode, Mail Draft,
// Password field) so Actilo can be unit-tested, demoed, and benchmarked
// deterministically without a display server or API key.
type MockDriver struct {
	mu           sync.RWMutex
	width        int
	height       int
	cursor       Point
	activeWindow string
	selectedText string
	darkMode     bool
	chartType    string // "line" or "bar"
	legendPos    string // "bottom" or "right"
	mailDraft    string
	mailSent     bool
	overlays     []OverlayShape
	history      []string
	heldKeys     map[string]bool
	userMovedTo  *Point // Simulates human mouse takeover during tests
	lensStates   []string
}

// SetCompanion records Actilo Lens state changes (used by tests and demos).
func (m *MockDriver) SetCompanion(state, caption string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lensStates = append(m.lensStates, state+":"+caption)
}

// NewMockDriver creates a ready-to-use interactive virtual desktop.
func NewMockDriver() *MockDriver {
	return &MockDriver{
		width:        1280,
		height:       720,
		cursor:       Point{X: 640, Y: 360},
		activeWindow: "Actilo Studio — Chart & Workspace",
		chartType:    "line",
		legendPos:    "bottom",
		mailDraft:    "Hi team, meeting moved to 3pm.",
		heldKeys:     make(map[string]bool),
	}
}

// Capabilities reports MockDriver features.
func (m *MockDriver) Capabilities() Capabilities {
	return Capabilities{
		Name:          "mock-sandbox",
		Accessibility: true,
		NativeOverlay: true,
		MouseTakeover: true,
	}
}

// SimulateUserMouseMove moves the cursor outside the agent's path to trigger
// human mouse-takeover detection in tests or interactive demos.
func (m *MockDriver) SimulateUserMouseMove(px, py int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pt := Point{X: px, Y: py}
	m.cursor = pt
	m.userMovedTo = &pt
}

// StateSnapshot returns a concise debug summary of the mock desktop state.
func (m *MockDriver) StateSnapshot() map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return map[string]any{
		"dark_mode":  m.darkMode,
		"chart_type": m.chartType,
		"legend_pos": m.legendPos,
		"mail_draft": m.mailDraft,
		"mail_sent":  m.mailSent,
		"history":    append([]string(nil), m.history...),
		"lens":       append([]string(nil), m.lensStates...),
	}
}

// Capture renders the current mock desktop state to a crisp 1280x720 RGBA image.
func (m *MockDriver) Capture(_ context.Context) (image.Image, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	img := image.NewRGBA(image.Rect(0, 0, m.width, m.height))
	bg := color.RGBA{R: 241, G: 245, B: 249, A: 255}
	card := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	accent := color.RGBA{R: 14, G: 165, B: 233, A: 255}
	barColor := color.RGBA{R: 56, G: 189, B: 248, A: 255}
	if m.darkMode {
		bg = color.RGBA{R: 15, G: 23, B: 42, A: 255}
		card = color.RGBA{R: 30, G: 41, B: 59, A: 255}
		accent = color.RGBA{R: 56, G: 189, B: 248, A: 255}
	}

	draw.Draw(img, img.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	// Top status bar
	fillRect(img, 0, 0, m.width, 44, color.RGBA{R: 15, G: 23, B: 42, A: 255})
	fillRect(img, 18, 12, 130, 32, accent)

	// Left window: Chart Editor card
	fillRect(img, 48, 84, 740, 660, card)
	fillRect(img, 48, 84, 740, 126, color.RGBA{R: 30, G: 58, B: 138, A: 255})

	// Draw Chart inside (90, 170) .. (680, 520)
	fillRect(img, 90, 170, 680, 520, color.RGBA{R: 226, G: 232, B: 240, A: 60})
	if m.chartType == "bar" {
		heights := []int{120, 210, 165, 260, 190}
		for i, h := range heights {
			x1 := 140 + i*95
			fillRect(img, x1, 490-h, x1+52, 490, barColor)
		}
	} else {
		// Line chart segments represented by markers
		pts := []int{430, 340, 380, 250, 290}
		for i, y := range pts {
			x := 155 + i*100
			fillRect(img, x-8, y-8, x+8, y+8, accent)
		}
	}

	// Legend indicator
	if m.legendPos == "right" {
		fillRect(img, 620, 200, 670, 280, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	} else {
		fillRect(img, 280, 498, 490, 518, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	}

	// Control buttons under chart
	fillRect(img, 90, 560, 230, 610, accent)                                     // Bar Chart button
	fillRect(img, 250, 560, 410, 610, color.RGBA{R: 99, G: 102, B: 241, A: 255}) // Legend Right
	fillRect(img, 430, 560, 590, 610, color.RGBA{R: 71, G: 85, B: 105, A: 255})  // Legend Below

	// Right window: Settings & Mail Draft
	fillRect(img, 780, 84, 1232, 660, card)
	fillRect(img, 810, 130, 1020, 180, color.RGBA{R: 51, G: 65, B: 85, A: 255})   // Dark Mode toggle
	fillRect(img, 810, 220, 1200, 320, color.RGBA{R: 203, G: 213, B: 225, A: 90}) // Mail draft box
	sendColor := color.RGBA{R: 239, G: 68, B: 68, A: 255}
	if m.mailSent {
		sendColor = color.RGBA{R: 16, G: 185, B: 129, A: 255}
	}
	fillRect(img, 810, 350, 990, 405, sendColor) // Send button (triggers safety confirm!)

	return img, nil
}

// Context returns simulated foreground window metadata.
func (m *MockDriver) Context(_ context.Context) (DesktopContext, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return DesktopContext{
		ActiveWindow: m.activeWindow,
		SelectedText: m.selectedText,
		ScreenWidth:  m.width,
		ScreenHeight: m.height,
		CursorX:      m.cursor.X,
		CursorY:      m.cursor.Y,
		DriverName:   "mock-sandbox",
	}, nil
}

// Elements returns normalized interactive controls, automatically redacting
// password fields when redactPasswords is enabled.
func (m *MockDriver) Elements(_ context.Context, redactPasswords bool) ([]Element, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	secretVal := "s3cr3t-password"
	if redactPasswords {
		secretVal = "[REDACTED]"
	}

	return []Element{
		{ID: 1, Role: "Button", Label: "Bar Chart", Value: m.chartType, X: 125, Y: 812, Width: 110, Height: 70},
		{ID: 2, Role: "Button", Label: "Legend Right", Value: m.legendPos, X: 258, Y: 812, Width: 125, Height: 70},
		{ID: 3, Role: "Button", Label: "Legend Below", Value: m.legendPos, X: 398, Y: 812, Width: 125, Height: 70},
		{ID: 4, Role: "ToggleButton", Label: "Dark Mode", Value: fmt.Sprintf("%v", m.darkMode), X: 715, Y: 215, Width: 164, Height: 70},
		{ID: 5, Role: "TextField", Label: "Mail Draft", Value: m.mailDraft, X: 785, Y: 375, Width: 305, Height: 138},
		{ID: 6, Role: "Button", Label: "Send", X: 703, Y: 524, Width: 140, Height: 76},
		{ID: 7, Role: "PasswordField", Label: "SMTP Password", Value: secretVal, X: 785, Y: 625, Width: 250, Height: 50, Redacted: redactPasswords},
	}, nil
}

// MoveMouse moves the virtual cursor.
func (m *MockDriver) MoveMouse(_ context.Context, px, py int, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cursor = Point{X: px, Y: py}
	m.userMovedTo = nil
	m.history = append(m.history, fmt.Sprintf("move(%d,%d)", px, py))
	return nil
}

// Click moves to (px, py) and triggers state transitions on matching mock UI controls.
func (m *MockDriver) Click(_ context.Context, px, py int, button string, count int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cursor = Point{X: px, Y: py}
	m.userMovedTo = nil
	m.history = append(m.history, fmt.Sprintf("click(%d,%d,%s,x%d)", px, py, button, count))

	switch {
	case inBox(px, py, 90, 560, 230, 610):
		m.chartType = "bar"
	case inBox(px, py, 250, 560, 410, 610):
		m.legendPos = "right"
	case inBox(px, py, 430, 560, 590, 610):
		m.legendPos = "bottom"
	case inBox(px, py, 810, 130, 1020, 180):
		m.darkMode = !m.darkMode
	case inBox(px, py, 810, 350, 990, 405):
		m.mailSent = true
	}
	return nil
}

// Drag simulates a drag gesture.
func (m *MockDriver) Drag(_ context.Context, x1, y1, x2, y2 int, button string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cursor = Point{X: x2, Y: y2}
	m.userMovedTo = nil
	m.history = append(m.history, fmt.Sprintf("drag(%d,%d->%d,%d,%s)", x1, y1, x2, y2, button))
	return nil
}

// Scroll records a scroll event.
func (m *MockDriver) Scroll(_ context.Context, px, py int, direction string, count int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if px > 0 || py > 0 {
		m.cursor = Point{X: px, Y: py}
	}
	m.history = append(m.history, fmt.Sprintf("scroll(%d,%d,%s,x%d)", px, py, direction, count))
	return nil
}

// TypeText updates the draft buffer and records the action.
func (m *MockDriver) TypeText(_ context.Context, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mailDraft = text
	m.history = append(m.history, fmt.Sprintf("type(%q)", text))
	return nil
}

// PressKey records key chords.
func (m *MockDriver) PressKey(_ context.Context, chord string, count int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.history = append(m.history, fmt.Sprintf("press(%s,x%d)", chord, count))
	return nil
}

// HoldKey records a held key.
func (m *MockDriver) HoldKey(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.heldKeys[key] = true
	m.history = append(m.history, fmt.Sprintf("hold(%s)", key))
	return nil
}

// ReleaseKeys releases one or all held keys.
func (m *MockDriver) ReleaseKeys(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if key == "" {
		m.heldKeys = make(map[string]bool)
	} else {
		delete(m.heldKeys, key)
	}
	m.history = append(m.history, fmt.Sprintf("release(%s)", key))
	return nil
}

// OpenApp switches simulated active window.
func (m *MockDriver) OpenApp(_ context.Context, target string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.activeWindow = target
	m.history = append(m.history, fmt.Sprintf("open(%s)", target))
	return nil
}

// OpenURL switches simulated active browser URL.
func (m *MockDriver) OpenURL(_ context.Context, rawURL string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.activeWindow = "Browser — " + rawURL
	m.history = append(m.history, fmt.Sprintf("url(%s)", rawURL))
	return nil
}

// CursorPosition returns the current cursor coordinate.
func (m *MockDriver) CursorPosition(_ context.Context) (Point, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cursor, nil
}

// AddOverlay stores an on-screen visual annotation.
func (m *MockDriver) AddOverlay(_ context.Context, shape OverlayShape) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	shape.CreatedAt = time.Now()
	if shape.ID != "" {
		filtered := m.overlays[:0]
		for _, o := range m.overlays {
			if o.ID != shape.ID {
				filtered = append(filtered, o)
			}
		}
		m.overlays = filtered
	}
	m.overlays = append(m.overlays, shape)
	return nil
}

// ClearOverlays removes one overlay by ID or all overlays when id is empty.
func (m *MockDriver) ClearOverlays(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(id) == "" {
		m.overlays = nil
		return nil
	}
	filtered := m.overlays[:0]
	for _, o := range m.overlays {
		if o.ID != id {
			filtered = append(filtered, o)
		}
	}
	m.overlays = filtered
	return nil
}

// Overlays returns a copy of current overlays.
func (m *MockDriver) Overlays() []OverlayShape {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]OverlayShape, len(m.overlays))
	copy(out, m.overlays)
	return out
}

func fillRect(img *image.RGBA, x1, y1, x2, y2 int, c color.RGBA) {
	draw.Draw(img, image.Rect(x1, y1, x2, y2), &image.Uniform{C: c}, image.Point{}, draw.Src)
}

func inBox(px, py, x1, y1, x2, y2 int) bool {
	return px >= x1 && px <= x2 && py >= y1 && py <= y2
}
