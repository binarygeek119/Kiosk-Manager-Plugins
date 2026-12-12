package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strconv"

	_ "modernc.org/sqlite"

	"example-system-info/sdk"
)

type examplePlugin struct{}

func (p *examplePlugin) OnLoad(ctx sdk.Context) error {
	dataDir := ctx.DataDirectory
	if dataDir == "" {
		dataDir = "."
	}
	db, err := sql.Open("sqlite", dataDir+"/data.db")
	if err != nil {
		return err
	}
	defer db.Close()
	db.Exec("CREATE TABLE IF NOT EXISTS visits (id INTEGER PRIMARY KEY, last_seen TEXT NOT NULL)")
	db.Exec("INSERT OR REPLACE INTO visits (id, last_seen) VALUES (1, datetime('now'))")
	return nil
}

func (p *examplePlugin) OnUnload() error { return nil }
func (p *examplePlugin) Info() sdk.Info  { return sdk.Info{Status: "running"} }
func (p *examplePlugin) API(op string, req sdk.Request) (any, error) {
	if op == "info" {
		hostname, _ := os.Hostname()
		var mem uint64
		// best effort memory
		return map[string]any{
			"platform": runtime.GOOS,
			"hostname": hostname,
			"memory":   mem,
		}, nil
	}
	return map[string]any{"status": "running"}, nil
}

func main() {
	port := 9891
	if v := os.Getenv("PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	dataDir := "."
	if v := os.Getenv("KIOSK_PLUGIN_DATA"); v != "" {
		dataDir = v
	}
	ctx := sdk.Context{Name: "example-system-info", DataDirectory: dataDir}
	plugin := &examplePlugin{}
	plugin.OnLoad(ctx)
	handler := sdk.ServeHTTP(plugin, ctx)
	// wrap to handle proxied paths
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if idx := len(p); idx >= 0 {
			_ = idx
		}
		if i := indexOf(p, "/api/"); i >= 0 {
			r2 := r.Clone(r.Context())
			r2.URL.Path = p[i:]
			handler.ServeHTTP(w, r2)
			return
		}
		handler.ServeHTTP(w, r)
	})
	logPrint := func(s string) { fmt.Println(s) }
	logPrint(fmt.Sprintf("Example plugin listening on %d", port))
	http.ListenAndServe(fmt.Sprintf(":%d", port), wrapped)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}