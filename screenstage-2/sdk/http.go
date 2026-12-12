package sdk

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
)

type Handler func(r *http.Request, body any) (any, error)

type Server struct {
	Manifest *Manifest
	Token    string
	Mux      *http.ServeMux
	mu       sync.Mutex
	events   *websocket.Conn
	OnCall   func(op string, payload any) (any, error)
}

func NewServer(manifest *Manifest, token string) *Server {
	s := &Server{Manifest: manifest, Token: token, Mux: http.NewServeMux()}
	s.Mux.HandleFunc("/__meta", s.meta)
	s.Mux.HandleFunc("/events", s.eventsHandler)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.Mux.ServeHTTP(w, r) }

func (s *Server) Handle(op, method string, handler Handler) {
	if method == "" {
		method = http.MethodPost
	}
	s.Mux.HandleFunc("/"+strings.TrimPrefix(op, "/"), func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method is not supported", nil)
			return
		}
		if s.Token != "" && r.Header.Get("kiosk-token") != s.Token {
			writeError(w, http.StatusForbidden, "invalid_token", "invalid kiosk token", nil)
			return
		}
		w.Header().Set("kiosk-token", s.Token)
		var body any
		if r.Method != http.MethodGet && r.Body != nil {
			json.NewDecoder(r.Body).Decode(&body)
		}
		result, err := handler(r, body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "plugin_error", err.Error(), nil)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	})
}

func (s *Server) ServeStatic(prefix, dir string) {
	s.Mux.Handle(prefix, http.StripPrefix(strings.TrimSuffix(prefix, "/"), http.FileServer(http.Dir(filepath.Clean(dir)))))
}

func (s *Server) Emit(name string, payload any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.events == nil {
		return nil
	}
	return s.events.WriteJSON(map[string]any{"type": "event", "name": name, "payload": payload})
}

func (s *Server) eventsHandler(w http.ResponseWriter, r *http.Request) {
	if s.Token != "" && r.Header.Get("kiosk-token") != s.Token {
		writeError(w, http.StatusForbidden, "invalid_token", "invalid kiosk token", nil)
		return
	}
	conn, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, http.Header{"kiosk-token": []string{s.Token}})
	if err != nil {
		return
	}
	s.mu.Lock()
	s.events = conn
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.events == conn {
			s.events = nil
		}
		s.mu.Unlock()
		conn.Close()
	}()
	for {
		var message struct {
			Type    string `json:"type"`
			ID      string `json:"id"`
			Op      string `json:"op"`
			Payload any    `json:"payload"`
		}
		if err := conn.ReadJSON(&message); err != nil {
			return
		}
		if message.Type == "call" && s.OnCall != nil {
			result, callErr := s.OnCall(message.Op, message.Payload)
			response := map[string]any{"type": "res", "id": message.ID, "payload": result}
			if callErr != nil {
				response["error"] = callErr.Error()
			}
			conn.WriteJSON(response)
		}
	}
}

func writeError(w http.ResponseWriter, status int, code, message string, detail any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(ErrorEnvelope{OK: false, Error: &ErrorBody{Code: code, Msg: message, Detail: detail}})
}
