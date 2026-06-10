package main

import (
	"context"
	"image/color"

	g "github.com/AllenDang/giu"

	"mod-downloader/logging"
)

// The GLFW backend enables vsync; keep giu's software throttle above display rates.
const vsyncTargetFPS uint = 1000

func main() {
	app := NewApp()
	ctx := context.Background()
	app.startup(ctx)
	defer app.shutdown(ctx)

	wnd := g.NewMasterWindow("mod-downloader", 1024, 768, 0)
	wnd.SetTargetFPS(vsyncTargetFPS)

	ui := newGIUUI(app)
	defer ui.close()
	if err := ui.registerEmbeddedFonts(); err != nil {
		logging.Warn("register embedded fonts failed", "error", err)
	}

	wnd.SetBgColor(color.RGBA{R: 27, G: 38, B: 54, A: 255})
	wnd.SetStyle(ui.theme())
	wnd.Run(ui.loop)
}
