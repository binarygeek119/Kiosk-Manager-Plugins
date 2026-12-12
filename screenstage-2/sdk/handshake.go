package sdk

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// Handshake starts the plugin HTTP server. The main app uses /__meta to
// verify that the process is serving the manifest it installed.
func Handshake(manifest *Manifest, port int, token string) *Server {
	server := NewServer(manifest, token)
	go http.ListenAndServe(":"+strconv.Itoa(port), server)
	return server
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	if s.Token != "" && r.Header.Get("kiosk-token") != s.Token {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.Header().Set("kiosk-token", s.Token)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "manifest": s.Manifest})
}
