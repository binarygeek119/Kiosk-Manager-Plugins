package sdk

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type Context struct {
	Name          string
	Manifest      map[string]any
	DataDirectory string
}

// ConfigDirectory returns the persistent per-plugin data directory. Plugin
// updates replace the code directory but never remove this directory.
func ConfigDirectory() string {
	if value := os.Getenv("KIOSK_PLUGIN_CONFIG"); value != "" {
		os.MkdirAll(value, 0750)
		return value
	}
	if value := os.Getenv("PLUGIN_CONFIG_DIR"); value != "" {
		os.MkdirAll(value, 0750)
		return value
	}
	if base := os.Getenv("KIOSK_PLUGIN_DIR"); base != "" {
		value := filepath.Join(base, "config")
		os.MkdirAll(value, 0750)
		return value
	}
	value := "/var/lib/kiosk-manager/plugins/config"
	os.MkdirAll(value, 0750)
	return value
}

type Request struct {
	Operation string
	Params    map[string]any
}

type Info struct {
	Status string `json:"status"`
}

type Plugin interface {
	OnLoad(ctx Context) error
	OnUnload() error
	API(op string, req Request) (any, error)
	Info() Info
}

// ServeHTTP wraps a Plugin into an HTTP handler exposing /ui and /api/*.
func ServeHTTP(p Plugin, ctx Context) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ui", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<h1>Plugin UI</h1>")
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		op := strings.TrimPrefix(r.URL.Path, "/api/")
		res, err := p.API(op, Request{Operation: op})
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(res)
	})
	return mux
}

// helper to avoid missing import
var _ = strings.TrimPrefix
