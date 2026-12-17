package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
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
	configDir  string
	pluginPort int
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
	flag.IntVar(&pluginPort, "plugin-port", 9890, "plugin port")
	flag.StringVar(&screen, "screen", "default", "screen name")
	flag.StringVar(&rotation, "rotation", "normal", "rotation")
	flag.StringVar(&library, "library", "movies", "library type")
	flag.StringVar(&identity, "identity", "none", "identity mode")
	flag.IntVar(&x, "x", 0, "x")
	flag.IntVar(&y, "y", 0, "y")
	flag.IntVar(&width, "width", 1920, "width")
	flag.IntVar(&height, "height", 1080, "height")
	flag.Parse()

	app := NewApp(configDir, pluginPort, screen, rotation, library, identity)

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
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Println("HANDLER CALLED: path=", r.URL.Path, "method=", r.Method)
				w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
				if r.URL.Path == "/api/state" {
					state := app.GetState()
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(state)
					return
				}
				path := r.URL.Path
				if path == "/" { path = "/index.html" }
				path = strings.TrimPrefix(path, "/")
				data, err := assets.ReadFile("frontend/dist/" + path)
				if err != nil {
					http.NotFound(w, r)
					return
				}
				if strings.HasSuffix(path, ".html") {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
				} else if strings.HasSuffix(path, ".css") {
					w.Header().Set("Content-Type", "text/css")
				} else if strings.HasSuffix(path, ".js") {
					w.Header().Set("Content-Type", "application/javascript")
				} else if strings.HasSuffix(path, ".png") {
					w.Header().Set("Content-Type", "image/png")
				} else if strings.HasSuffix(path, ".jpg") || strings.HasSuffix(path, ".jpeg") {
					w.Header().Set("Content-Type", "image/jpeg")
				} else if strings.HasSuffix(path, ".svg") {
					w.Header().Set("Content-Type", "image/svg+xml")
				}
				fmt.Println("HANDLER: path=", path, "content-type=", w.Header().Get("Content-Type"), "datalen=", len(data))
				w.Write(data)
			}),
		},
		Bind: []interface{}{app},
		OnStartup: func(ctx context.Context) {
			app.SetContext(ctx)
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
