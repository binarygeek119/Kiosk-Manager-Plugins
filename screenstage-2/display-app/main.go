package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
)

//go:embed all:frontend/dist
var assets embed.FS

var (
	configDir string
	screen    string
	rotation  string
	library   string
	identity  string
	x         int
	y         int
	width     int
	height    int
)

func main() {
	flag.StringVar(&configDir, "config-dir", "/var/lib/kiosk-manager/plugins/config", "config directory")
	flag.StringVar(&screen, "screen", "default", "screen name")
	flag.StringVar(&rotation, "rotation", "normal", "rotation")
	flag.StringVar(&library, "library", "movies", "library type")
	flag.StringVar(&identity, "identity", "none", "identity mode")
	flag.IntVar(&x, "x", 0, "x")
	flag.IntVar(&y, "y", 0, "y")
	flag.IntVar(&width, "width", 1920, "width")
	flag.IntVar(&height, "height", 1080, "height")
	flag.Parse()

	app := NewApp(configDir, screen, rotation, library, identity)

	err := wails.Run(&options.App{
		Title:       "ScreenStage 2 - " + screen,
		Width:       width,
		Height:      height,
		MinWidth:    width,
		MinHeight:   height,
		MaxWidth:    width,
		MaxHeight:   height,
		Frameless:   true,
		AlwaysOnTop: true,
		Linux: &linux.Options{
			WebviewGpuPolicy: linux.WebviewGpuPolicyOnDemand,
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		Bind: []interface{}{app},
		OnStartup: func(ctx context.Context) {
			go func() {
				time.Sleep(2 * time.Second)
				runtime.WindowSetPosition(ctx, x, y)
				runtime.WindowSetSize(ctx, width, height)
			}()
		},
	})
	if err != nil {
		fmt.Println("Error:", err)
		os.Exit(1)
	}
}
