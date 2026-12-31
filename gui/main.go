//go:build windows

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

var version = "dev"

const maxLogSize = 5 << 20

func openGUILogFile(logDir string) (*os.File, string, error) {
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, "", err
	}
	logPath := filepath.Join(logDir, "gui.log")
	if info, err := os.Stat(logPath); err == nil && info.Size() >= maxLogSize {
		rotatedPath := logPath + ".1"
		if err := os.Remove(rotatedPath); err != nil && !os.IsNotExist(err) {
			return nil, "", err
		}
		if err := os.Rename(logPath, rotatedPath); err != nil {
			return nil, "", err
		}
	} else if err != nil && !os.IsNotExist(err) {
		return nil, "", err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, "", err
	}
	return f, logPath, nil
}

func main() {
	// Write log to file with size rotation for debugging
	if cacheDir, err := os.UserCacheDir(); err == nil {
		logDir := filepath.Join(cacheDir, "multi-isp-proxy")
		if f, _, err := openGUILogFile(logDir); err == nil {
			defer f.Close()
			log.SetOutput(f)
			log.SetFlags(log.LstdFlags)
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
		// OnBeforeClose is called by Wails on Quit(). Returning true
		// PREVENTS the close. We only prevent when the user has NOT yet
		// chosen "Quit" from the tray (i.e. they pressed the window X,
		// which with HideWindowOnClose just hides the window anyway).
		OnBeforeClose: func(ctx context.Context) bool {
			return !app.IsQuitRequested()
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
