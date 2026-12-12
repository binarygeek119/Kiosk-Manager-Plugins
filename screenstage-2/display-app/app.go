package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type DisplayState struct {
	Title      string `json:"title"`
	Tagline    string `json:"tagline"`
	Actors     string `json:"actors"`
	Studio     string `json:"studio"`
	Rating     string `json:"rating"`
	Progress   int    `json:"progress"`
	TimeText   string `json:"timeText"`
	Poster     string `json:"poster"`
	Rotation   string `json:"rotation"`
	HasItem    bool   `json:"hasItem"`
	UserName   string `json:"userName"`
	DeviceName string `json:"deviceName"`
	Identity   string `json:"identity"`
	StartedAt  int64  `json:"startedAt"`
	DurationMs int64  `json:"durationMs"`
}

type App struct {
	configDir    string
	rotation     string
	screen       string
	library      string
	identity     string
	idleMovieID  string
	idleLast     time.Time
	mu           sync.Mutex
}

func NewApp(configDir, screen, rotation, library, identity string) *App {
	return &App{configDir: configDir, screen: screen, rotation: rotation, library: library, identity: identity}
}

func (a *App) GetState() DisplayState {
	state := DisplayState{Rotation: a.rotation, Title: "Configure ScreenStage 2", Identity: a.identity}
	dbPath := filepath.Join(a.configDir, "metadata.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return state
	}
	defer db.Close()

	var id, libType, title, tagline, actorsJSON, studio, rating string
	var startedAt, durationMs int64
	var userName, deviceName string
	row := db.QueryRow(`SELECT np.id, m.library_type, m.title, m.tagline, m.actors_json, m.studio, m.official_rating, np.started_at, np.duration, np.user_name, np.device_name FROM now_playing np JOIN movies m ON m.id=np.id LIMIT 1`)
	if err := row.Scan(&id, &libType, &title, &tagline, &actorsJSON, &studio, &rating, &startedAt, &durationMs, &userName, &deviceName); err != nil {
		// nothing playing: rotate a random cached movie every 60s
		a.mu.Lock()
		if a.idleMovieID == "" || time.Since(a.idleLast) >= 60*time.Second {
			assign := a.library
			if assign == "" {
				assign = "movies"
			}
			row2 := db.QueryRow(`SELECT id, library_type, title, tagline, actors_json, studio, official_rating, runtime_ticks FROM movies WHERE library_type=? ORDER BY RANDOM() LIMIT 1`, assign)
			var rt int64
			if err := row2.Scan(&id, &libType, &title, &tagline, &actorsJSON, &studio, &rating, &rt); err != nil {
				a.mu.Unlock()
				return state
			}
			a.idleMovieID = id
			a.idleLast = time.Now()
			startedAt = 0
			durationMs = 0
		} else {
			// reload the same movie
			row2 := db.QueryRow(`SELECT id, library_type, title, tagline, actors_json, studio, official_rating, runtime_ticks FROM movies WHERE id=?`, a.idleMovieID)
			var rt int64
			if err := row2.Scan(&id, &libType, &title, &tagline, &actorsJSON, &studio, &rating, &rt); err != nil {
				a.idleMovieID = ""
				a.mu.Unlock()
				return state
			}
			startedAt = 0
			durationMs = 0
		}
		a.mu.Unlock()
		userName = ""
		deviceName = ""
	}

	a.mu.Lock()
	a.idleMovieID = ""
	a.mu.Unlock()
	state.HasItem = true
	state.Title = title
	state.Tagline = tagline
	state.Studio = studio
	state.Rating = rating
	state.UserName = userName
	state.DeviceName = deviceName
	state.StartedAt = startedAt
	state.DurationMs = durationMs
	actors := []string{}
	if actorsJSON != "" {
		json.Unmarshal([]byte(actorsJSON), &actors)
	}
	state.Actors = strings.Join(actors, ", ")

	// compute progress locally
	now := time.Now().UnixMilli()
	if durationMs > 0 {
		elapsed := now - startedAt
		if elapsed < 0 {
			elapsed = 0
		}
		state.Progress = int(elapsed * 100 / durationMs)
		if state.Progress > 100 {
			state.Progress = 100
		}
	}
	elapsed := time.Now().UnixMilli() - startedAt
	if elapsed < 0 {
		elapsed = 0
	}
	state.TimeText = fmt.Sprintf("%s / %s", formatTicks(elapsed), formatTicks(durationMs))

	posterPath := filepath.Join(a.configDir, "posters", libType, id+".jpg")
	if data, err := os.ReadFile(posterPath); err == nil {
		state.Poster = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
	}
	return state
}

func formatTicks(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	totalSec := ms / 1000
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func (a *App) Close() {
	os.Exit(0)
}
