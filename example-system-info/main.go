package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"strconv"

	_ "modernc.org/sqlite"

	"example-system-info/sdk"
)

var (
	port  int
	token string
)

func init() {
	if v := os.Getenv("KM_PLUGIN_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	} else if v := os.Getenv("PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	if port == 0 {
		port = 9891
	}
	token = os.Getenv("KIOSK_PLUGIN_TOKEN")
}

func main() {
	manifestBytes, _ := os.ReadFile("manifest.json")
	var manifest sdk.Manifest
	json.Unmarshal(manifestBytes, &manifest)

	// ensure settings/visits db
	d := sdk.Open()
	if d != nil {
		d.Get("init")
	}

	ctx := sdk.Context{Name: "example-system-info", DataDirectory: sdk.ConfigDirectory(), ConfigDirectory: sdk.ConfigDirectory(), Manifest: &manifest}
	plugin := &examplePlugin{}
	plugin.OnLoad(ctx)

	server := sdk.Handshake(&manifest, port, token)
	server.Handle("api/info", "GET", func(r *http.Request, body any) (any, error) {
		hostname, _ := os.Hostname()
		return map[string]any{
			"platform": runtime.GOOS,
			"hostname": hostname,
			"memory":   0,
		}, nil
	})

	// keep process alive
	select {}
}

type examplePlugin struct{}

func (p *examplePlugin) OnLoad(ctx sdk.Context) error {
	d := sdk.Open()
	if d != nil {
		d.Set("last_seen", "now")
	}
	return nil
}
func (p *examplePlugin) OnUnload() error { return nil }
func (p *examplePlugin) Info() sdk.Info  { return sdk.Info{Status: "running"} }
func (p *examplePlugin) API(op string, req sdk.Request) (any, error) {
	return map[string]any{"status": "running"}, nil
}

var _ = sql.Open
var _ = http.Server{}