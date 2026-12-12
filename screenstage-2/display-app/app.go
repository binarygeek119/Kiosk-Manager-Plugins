package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type DisplayState struct {
	Title     string `json:"title"`
	Tagline   string `json:"tagline"`
	Actors    string `json:"actors"`
	Studio    string `json:"studio"`
	Rating    string `json:"rating"`
	Progress  int    `json:"progress"`
	TimeText  string `json:"timeText"`
	Poster    string `json:"poster"`
	Rotation  string `json:"rotation"`
	HasItem   bool   `json:"hasItem"`
}

type App struct {
	configDir string
	rotation  string
	screen    string
}

func NewApp(configDir, screen, rotation string) *App {
	return &App{configDir: configDir, screen: screen, rotation: rotation}
}

func (a *App) GetState() DisplayState {
	state := DisplayState{Rotation: a.rotation, Title: "Configure ScreenStage 2"}
	dbPath := filepath.Join(a.configDir, "metadata.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return state
	}
	defer db.Close()

	// find current item (session first, then assignment)
	var id, libType, title, tagline, actorsJSON, studio, rating string
	var pos, runtime int64
	row := db.QueryRow(`SELECT i.id, i.library_type, i.title, i.tagline, i.actors_json, i.studio, i.official_rating, COALESCE(s.position_ticks,0), COALESCE(s.runtime_ticks,i.runtime_ticks) FROM movies i LEFT JOIN sessions s ON s.item_id=i.id AND s.is_paused=0 ORDER BY s.last_updated DESC, i.title LIMIT 1`)
	if err := row.Scan(&id, &libType, &title, &tagline, &actorsJSON, &studio, &rating, &pos, &runtime); err != nil {
		// fallback by assignment
		assign := "movies"
		// try config assignments from settings db
		settingsDB, _ := sql.Open("sqlite", filepath.Join(a.configDir, "screenstage-2.db"))
		if settingsDB != nil {
			defer settingsDB.Close()
			var raw string
			if err := settingsDB.QueryRow("SELECT value FROM settings WHERE key='assignments'").Scan(&raw); err == nil && raw != "" {
				var m map[string]string
				if json.Unmarshal([]byte(raw), &m) == nil {
					if v, ok := m[a.screen]; ok && v != "" {
						assign = v
					}
				}
			}
		}
		row2 := db.QueryRow(`SELECT id, library_type, title, tagline, actors_json, studio, official_rating, runtime_ticks FROM movies WHERE library_type=? ORDER BY title LIMIT 1`, assign)
		var rt int64
		if err := row2.Scan(&id, &libType, &title, &tagline, &actorsJSON, &studio, &rating, &rt); err != nil {
			return state
		}
		runtime = rt
		pos = 0
	}

	state.HasItem = true
	state.Title = title
	state.Tagline = tagline
	state.Studio = studio
	state.Rating = rating
	actors := []string{}
	if actorsJSON != "" {
		json.Unmarshal([]byte(actorsJSON), &actors)
	}
	state.Actors = strings.Join(actors, ", ")
	if runtime > 0 {
		state.Progress = int(pos * 100 / runtime)
		if state.Progress > 100 {
			state.Progress = 100
		}
	}
	state.TimeText = fmt.Sprintf("%s / %s", formatTicks(pos), formatTicks(runtime))

	// poster
	posterPath := filepath.Join(a.configDir, "posters", libType, id+".jpg")
	if data, err := os.ReadFile(posterPath); err == nil {
		state.Poster = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
	}
	return state
}

func formatTicks(t int64) string {
	d := t / 10000 // ms
	h := d / 3600000
	d -= h * 3600000
	m := d / 60000
	d -= m * 60000
	s := d / 1000
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func (a *App) Greet(name string) string { return "Hello " + name }
