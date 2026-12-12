package sdk

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type Context struct {
	Name           string
	Manifest       map[string]any
	DataDirectory  string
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

var _ = strings.TrimPrefix
