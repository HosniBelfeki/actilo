// Package desktop shows Actilo on the real Windows desktop: a frameless,
// always-on-top pill with frosted acrylic behind it (your windows stay
// visible through it), and a transparent, click-through layer that draws the
// Actilo Lens. Both render the TypeScript UI served by the engine, in
// Microsoft Edge WebView2.
package desktop

import "context"

// Options configures the desktop surfaces.
type Options struct {
	// PillURL and LensURL are the pages to show (served by the Actilo engine).
	PillURL string
	LensURL string
	// DataDir holds the WebView2 profile.
	DataDir string
	// OnQuit is called when the user quits from the pill. reason says how
	// (the Quit menu, or the window being closed).
	OnQuit func(reason string)
	// Debug enables WebView2 developer tools and context menus.
	Debug bool
}

// Surfaces are the running desktop windows.
type Surfaces interface {
	// Close removes the windows.
	Close()
}

// Start opens the pill and the Lens layer. It returns an error when the
// desktop UI cannot run (not Windows, or no WebView2 runtime), so the caller
// can fall back to a browser window.
func Start(ctx context.Context, opt Options) (Surfaces, error) {
	return start(ctx, opt)
}
