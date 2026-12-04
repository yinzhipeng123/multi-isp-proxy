package main

import (
	"context"
	"embed"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend
var assets embed.FS

func main() {
	// Write log to file for debugging
	if cacheDir, err := os.UserCacheDir(); err == nil {
		logDir := filepath.Join(cacheDir, "multi-isp-proxy")
		if err := os.MkdirAll(logDir, 0o700); err == nil {
			if f, err := os.OpenFile(filepath.Join(logDir, "gui.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
				log.SetOutput(f)
				log.SetFlags(log.LstdFlags)
			}
		}
	}

	// Sub-filesystem rooted at the "frontend" directory
	frontendAssets, err := fs.Sub(assets, "frontend")
	if err != nil {
		log.Fatalf("Failed to load frontend assets: %v", err)
	}

	app := NewApp()

	err = wails.Run(&options.App{
		Title:     "Multi ISP Proxy",
		Width:     900,
		Height:    700,
		MinWidth:  750,
		MinHeight: 600,
		// Closing the window (X button) hides to tray instead of quitting.
		HideWindowOnClose: true,
		AssetServer: &assetserver.Options{
			Assets: frontendAssets,
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		OnDomReady: app.domReady,
		// OnBeforeClose: allow the close only when quit was requested from tray.
		// When HideWindowOnClose is true, returning true here still lets the
		// window hide (tray path). We use quitRequested to distinguish the
		// tray "Quit" menu from the window X button.
		OnBeforeClose: func(ctx context.Context) bool {
			return app.quitRequested
		},
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			BackdropType:         windows.Mica,
		},
		BackgroundColour: &options.RGBA{R: 15, G: 17, B: 23, A: 1},
	})
	if err != nil {
		log.Printf("Wails Run error: %v", err)
		os.Stderr.WriteString("Wails Run error: " + err.Error() + "\n")
		os.Exit(1)
	}
}
