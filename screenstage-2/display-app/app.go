package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	_ "image/jpeg"
	_ "modernc.org/sqlite"
)

type DisplayState struct {
	Title                string  `json:"Title"`
	Year                 int     `json:"Year"`
	Tagline              string  `json:"Tagline"`
	Plot                 string  `json:"Plot"`
	TaglineMode          string  `json:"TaglineMode"`
	Actors               string  `json:"Actors"`
	Studio               string  `json:"Studio"`
	Rating               string  `json:"Rating"`
	CommunityRating      float64 `json:"CommunityRating"`
	Progress             int     `json:"Progress"`
	TimeText             string  `json:"TimeText"`
	Poster               string  `json:"Poster"`
	Backdrop             string  `json:"Backdrop"`
	Logo                 string  `json:"Logo"`
	ClearArt             string  `json:"ClearArt"`
	ActorImages          string  `json:"ActorImages"`
	ActorImagesData      string  `json:"ActorImagesData"`
	Directors            string  `json:"Directors"`
	DirectorImagesData   string  `json:"DirectorImagesData"`
	Is3D                 bool    `json:"Is3D"`
	ShowIcons            bool    `json:"ShowIcons"`
	TextMode             string  `json:"TextMode"`
	ShowTagline          bool    `json:"ShowTagline"`
	ShowPlot             bool    `json:"ShowPlot"`
	ShowBoth             bool    `json:"ShowBoth"`
	TaglineDuration      int     `json:"TaglineDuration"`
	ShowActorNames       bool    `json:"ShowActorNames"`
	ShowActorBubbles     bool    `json:"ShowActorBubbles"`
	Type2d3dMode         string  `json:"Type2d3dMode"`
	Type2d3dSwapTime     int     `json:"Type2d3dSwapTime"`
	TrimYear             bool    `json:"TrimYear"`
	ShowYear             bool    `json:"ShowYear"`
	ShowBackground       bool    `json:"ShowBackground"`
	BgBlur               int     `json:"BgBlur"`
	PosterShadow         int     `json:"PosterShadow"`
	ScreenMargin         int     `json:"ScreenMargin"`
	ElementPadding       float64 `json:"ElementPadding"`
	GlobalScale          int     `json:"GlobalScale"`
	AutoFit              bool    `json:"AutoFit"`
	PosterScale          int     `json:"PosterScale"`
	TitleScale           int     `json:"TitleScale"`
	TaglineScale         int     `json:"TaglineScale"`
	ActorsScale          int     `json:"ActorsScale"`
	BubblesScale         int     `json:"BubblesScale"`
	BadgesScale          int     `json:"BadgesScale"`
	StarsScale           int     `json:"StarsScale"`
	PosterTexture          string `json:"PosterTexture"`
	BackgroundTexture      string `json:"BackgroundTexture"`
	PosterTextureStrength  int    `json:"PosterTextureStrength"`
	BackgroundTextureStrength int  `json:"BackgroundTextureStrength"`
	PosterDim             int    `json:"PosterDim"`
	BackgroundDim         int    `json:"BackgroundDim"`
	ColorCodedAreas       bool   `json:"ColorCodedAreas"`
	Has2D                bool    `json:"Has2D"`
	Has3D                bool    `json:"Has3D"`
	AspectRatio          string  `json:"AspectRatio"`
	AudioFormat          string  `json:"AudioFormat"`
	MediaType            string  `json:"MediaType"`
	MediaServer          string  `json:"MediaServer"`
	MediaServerConnected bool    `json:"MediaServerConnected"`
	Rotation             string  `json:"Rotation"`
	HasItem              bool    `json:"HasItem"`
	UserName             string  `json:"UserName"`
	DeviceName           string  `json:"DeviceName"`
	Identity             string  `json:"Identity"`
	StartedAt            int64   `json:"StartedAt"`
	DurationMs           int64   `json:"DurationMs"`
}

type App struct {
	configDir   string
	pluginPort  int
	ctx         context.Context
	rotation    string
	screen      string
	library     string
	identity    string
	idleMovieID string
	idleLast    time.Time
	mu          sync.Mutex
}

func NewApp(configDir string, pluginPort int, screen, rotation, library, identity string) *App {
	return &App{configDir: configDir, pluginPort: pluginPort, screen: screen, rotation: rotation, library: library, identity: identity}
}

func (a *App) GetState() DisplayState {
	state := DisplayState{Rotation: a.rotation, Title: "Configure ScreenStage 2", Identity: a.identity}
	posterDuration := 60
	// read UI settings from ScreenStage.db
	settingsDB, _ := sql.Open("sqlite", filepath.Join(a.configDir, "ScreenStage.db"))
	if settingsDB != nil {
		defer settingsDB.Close()
		getSetting := func(key, fallback string) string {
			var v string
			if err := settingsDB.QueryRow("SELECT value FROM jellyfin WHERE key=?", key).Scan(&v); err == nil && v != "" {
				return v
			}
			return fallback
		}
		state.ShowIcons = getSetting("uiShowIcons", "true") == "true"
		state.TextMode = getSetting("uiTextMode", "text")
		state.ShowTagline = getSetting("uiShowTagline", "true") == "true"
		state.TaglineMode = getSetting("uiTaglineMode", "tagline")
		state.ShowPlot = getSetting("uiShowPlot", "false") == "true"
		state.ShowBoth = getSetting("uiShowBoth", "false") == "true"
		if v, err := strconv.Atoi(getSetting("uiTaglineDuration", "5")); err == nil {
			state.TaglineDuration = v
		} else {
			state.TaglineDuration = 5
		}
		state.ShowActorNames = getSetting("uiShowActorNames", "true") == "true"
		state.ShowActorBubbles = getSetting("uiShowActorBubbles", "false") == "true"
		state.Type2d3dMode = getSetting("uiType2d3dMode", "both")
		if v, err := strconv.Atoi(getSetting("uiType2d3dSwapTime", "5")); err == nil {
			state.Type2d3dSwapTime = v
		} else {
			state.Type2d3dSwapTime = 5
		}
		state.TrimYear = getSetting("uiTrimYear", "false") == "true"
		state.ShowYear = getSetting("uiShowYear", "true") == "true"
		state.ShowBackground = getSetting("uiShowBackground", "true") == "true"
		if v, err := strconv.Atoi(getSetting("uiBgBlur", "0")); err == nil {
			state.BgBlur = v
		}
		if v, err := strconv.Atoi(getSetting("uiPosterShadow", "0")); err == nil {
			state.PosterShadow = v
		}
		if v, err := strconv.Atoi(getSetting("uiScreenMargin", "4")); err == nil {
			state.ScreenMargin = v
		} else {
			state.ScreenMargin = 4
		}
		if v, err := strconv.ParseFloat(getSetting("uiElementPadding", "0.5"), 64); err == nil {
			state.ElementPadding = v
		} else {
			state.ElementPadding = 0.5
		}
		if v, err := strconv.Atoi(getSetting("uiGlobalScale", "100")); err == nil {
			state.GlobalScale = v
		} else {
			state.GlobalScale = 100
		}
		state.AutoFit = getSetting("uiAutoFit", "true") == "true"
		for _, kv := range []struct {
			key string
			dst *int
		}{
			{"uiPosterScale", &state.PosterScale},
			{"uiTitleScale", &state.TitleScale},
			{"uiTaglineScale", &state.TaglineScale},
			{"uiActorsScale", &state.ActorsScale},
			{"uiBubblesScale", &state.BubblesScale},
			{"uiBadgesScale", &state.BadgesScale},
			{"uiStarsScale", &state.StarsScale},
		} {
			if v, err := strconv.Atoi(getSetting(kv.key, "100")); err == nil {
				*kv.dst = v
			} else {
				*kv.dst = 100
			}
		}
		if v, err := strconv.Atoi(getSetting("uiPosterDuration", "60")); err == nil && v > 0 {
			posterDuration = v
		}
		state.PosterTexture = getSetting("uiPosterTexture", "")
		state.BackgroundTexture = getSetting("uiBackgroundTexture", "")
		if v, err := strconv.Atoi(getSetting("uiPosterTextureStrength", "50")); err == nil { state.PosterTextureStrength = v } else { state.PosterTextureStrength = 50 }
		if v, err := strconv.Atoi(getSetting("uiBackgroundTextureStrength", "50")); err == nil { state.BackgroundTextureStrength = v } else { state.BackgroundTextureStrength = 50 }
		if v, err := strconv.Atoi(getSetting("uiPosterDim", "0")); err == nil { state.PosterDim = v }
		if v, err := strconv.Atoi(getSetting("uiBackgroundDim", "0")); err == nil { state.BackgroundDim = v }
		// media server connection / provider
		provider := getSetting("mediaServer", "Jellyfin")
		if provider == "" {
			provider = "Jellyfin"
		}
		state.MediaServer = provider
		if provider == "Jellyfin" {
			u := getSetting("jellyfinUrl", "")
			k := getSetting("apiKey", "")
			uid := getSetting("userId", "")
			state.MediaServerConnected = (u != "" && k != "" && uid != "")
		} else {
			// other providers are considered connected when selected
			state.MediaServerConnected = true
		}
	}
	dbPath := filepath.Join(a.configDir, "metadata.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return state
	}
	defer db.Close()
	db.Exec("PRAGMA busy_timeout=5000")

	var id, libType, title string
	var tagline, overview, actorsJSON, studio, rating sql.NullString
	var startedAt, durationMs int64
	var userName, deviceName sql.NullString
	var backdropPath sql.NullString
	var logoPath sql.NullString
	var clearartPath sql.NullString
	var actorImages, directorImages, directorsJSON sql.NullString
	var is3D int
	var aspectRatio sql.NullString
	var audioFormat sql.NullString
	var mediaType sql.NullString
	var has2D, has3D int
	var communityRating sql.NullFloat64
	var year int
	row := db.QueryRow(`SELECT np.id, m.library_type, m.title, m.year, m.tagline, m.overview, m.actors_json, m.studio, m.official_rating, np.started_at, np.duration, np.user_name, np.device_name, m.backdrop_path, m.is_3d, m.aspect_ratio, m.audio_format, m.media_type, m.has_2d, m.has_3d, m.community_rating, m.logo_path, m.clearart_path, m.directors_json, m.director_images, m.actor_images FROM now_playing np JOIN movies m ON m.id=np.id LIMIT 1`)
	if err := row.Scan(&id, &libType, &title, &year, &tagline, &overview, &actorsJSON, &studio, &rating, &startedAt, &durationMs, &userName, &deviceName, &backdropPath, &is3D, &aspectRatio, &audioFormat, &mediaType, &has2D, &has3D, &communityRating, &logoPath, &clearartPath, &directorsJSON, &directorImages, &actorImages); err != nil {
		// nothing playing: rotate a random cached movie every 60s
		a.mu.Lock()
		if a.idleMovieID == "" || time.Since(a.idleLast) >= time.Duration(posterDuration)*time.Second {
			assign := a.library
			if assign == "" {
				assign = "movies"
			}
			// try plugin coordinator first
			picked := ""
			if a.pluginPort > 0 {
				u := fmt.Sprintf("http://127.0.0.1:%d/api/display-pick?screen=%s&library=%s", a.pluginPort, url.QueryEscape(a.screen), url.QueryEscape(assign))
				client := &http.Client{Timeout: 2 * time.Second}
				if resp, err := client.Get(u); err == nil {
					var pr struct {
						ID string `json:"id"`
					}
					if json.NewDecoder(resp.Body).Decode(&pr) == nil && pr.ID != "" {
						picked = pr.ID
					}
					resp.Body.Close()
				}
			}
			var row2 *sql.Row
			if picked != "" {
				row2 = db.QueryRow(`SELECT id, library_type, title, year, tagline, overview, actors_json, studio, official_rating, runtime_ticks, backdrop_path, is_3d, aspect_ratio, audio_format, media_type, has_2d, has_3d, community_rating, logo_path, clearart_path, actor_images FROM movies WHERE id=?`, picked)
			} else {
				row2 = db.QueryRow(`SELECT id, library_type, title, year, tagline, overview, actors_json, studio, official_rating, runtime_ticks, backdrop_path, is_3d, aspect_ratio, audio_format, media_type, has_2d, has_3d, community_rating, logo_path, clearart_path, actor_images FROM movies WHERE library_type=? ORDER BY RANDOM() LIMIT 1`, assign)
			}
			var rt int64
			if err := row2.Scan(&id, &libType, &title, &year, &tagline, &overview, &actorsJSON, &studio, &rating, &rt, &backdropPath, &is3D, &aspectRatio, &audioFormat, &mediaType, &has2D, &has3D, &communityRating, &logoPath, &clearartPath, &directorsJSON, &directorImages, &actorImages); err != nil {
				a.mu.Unlock()
				return state
			}
			a.idleMovieID = id
			a.idleLast = time.Now()
			startedAt = 0
			durationMs = 0
		} else {
			// reload the same movie
			row2 := db.QueryRow(`SELECT id, library_type, title, year, tagline, overview, actors_json, studio, official_rating, runtime_ticks, backdrop_path, is_3d, aspect_ratio, audio_format, media_type, has_2d, has_3d, community_rating, logo_path, clearart_path, actor_images FROM movies WHERE id=?`, a.idleMovieID)
			var rt int64
			if err := row2.Scan(&id, &libType, &title, &year, &tagline, &overview, &actorsJSON, &studio, &rating, &rt, &backdropPath, &is3D, &aspectRatio, &audioFormat, &mediaType, &has2D, &has3D, &communityRating, &logoPath, &clearartPath, &directorsJSON, &directorImages, &actorImages); err != nil {
				a.idleMovieID = ""
				a.mu.Unlock()
				return state
			}
			startedAt = 0
			durationMs = 0
		}
		a.mu.Unlock()
		userName = sql.NullString{}
		deviceName = sql.NullString{}
	}

	state.HasItem = true
	state.Is3D = is3D == 1
	state.Has2D = has2D == 1
	state.Has3D = has3D == 1
	state.AspectRatio = aspectRatio.String
	state.AudioFormat = audioFormat.String
	state.MediaType = mediaType.String
	if communityRating.Valid {
		state.CommunityRating = communityRating.Float64
	} else {
		state.CommunityRating = 0
	}
	// load logo/clearart/actor images
	if logoPath.Valid && logoPath.String != "" {
		fullPath := logoPath.String
		if !filepath.IsAbs(fullPath) {
			fullPath = filepath.Join(a.configDir, fullPath)
		}
		if data, err := os.ReadFile(fullPath); err == nil {
			state.Logo = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
		}
	}
	if clearartPath.Valid && clearartPath.String != "" {
		fullPath := clearartPath.String
		if !filepath.IsAbs(fullPath) {
			fullPath = filepath.Join(a.configDir, fullPath)
		}
		if data, err := os.ReadFile(fullPath); err == nil {
			state.ClearArt = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
		}
	}
	if actorImages.Valid && actorImages.String != "" {
		state.ActorImages = actorImages.String
		// Load actor images as base64 data URLs
		var paths []string
		json.Unmarshal([]byte(actorImages.String), &paths)
		var dataURLs []string
		for _, p := range paths {
			fullPath := p
			if !filepath.IsAbs(p) {
				fullPath = filepath.Join(a.configDir, p)
			}
			if data, err := os.ReadFile(fullPath); err == nil {
				dataURLs = append(dataURLs, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(data))
			}
		}
		if len(dataURLs) > 0 {
			b, _ := json.Marshal(dataURLs)
			state.ActorImagesData = string(b)
		}
	}
	if directorsJSON.Valid && directorsJSON.String != "" {
		state.Directors = directorsJSON.String
	}
	if directorImages.Valid && directorImages.String != "" {
		var paths []string
		json.Unmarshal([]byte(directorImages.String), &paths)
		var dataURLs []string
		for _, p := range paths {
			fullPath := p
			if !filepath.IsAbs(p) {
				fullPath = filepath.Join(a.configDir, p)
			}
			if data, err := os.ReadFile(fullPath); err == nil {
				dataURLs = append(dataURLs, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(data))
			}
		}
		if len(dataURLs) > 0 {
			b, _ := json.Marshal(dataURLs)
			state.DirectorImagesData = string(b)
		}
	}
	state.Title = title
	state.Year = year
	state.Tagline = tagline.String
	state.Plot = overview.String
	state.Studio = studio.String
	state.Rating = rating.String
	state.UserName = userName.String
	state.DeviceName = deviceName.String
	state.StartedAt = startedAt
	state.DurationMs = durationMs
	actors := []string{}
	if actorsJSON.Valid && actorsJSON.String != "" {
		json.Unmarshal([]byte(actorsJSON.String), &actors)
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
		// Resize poster to fit display (max 480x640) to reduce data URL size
		img, _, err := image.Decode(bytes.NewReader(data))
		if err == nil {
			bounds := img.Bounds()
			srcW, srcH := bounds.Dx(), bounds.Dy()
			// Calculate scale to fit within 480x640
			scaleW := float64(480) / float64(srcW)
			scaleH := float64(640) / float64(srcH)
			scale := scaleW
			if scaleH < scale {
				scale = scaleH
			}
			if scale > 1 {
				scale = 1 // Don't upscale
			}
			dstW := int(float64(srcW) * scale)
			dstH := int(float64(srcH) * scale)
			if dstW < 1 {
				dstW = 1
			}
			if dstH < 1 {
				dstH = 1
			}
			dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
			draw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, draw.Over, nil)
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 80}); err == nil {
				state.Poster = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
				// poster resized successfully
			} else {
				state.Poster = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
				_ = err
			}
		} else {
			state.Poster = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
			_ = err
		}
	} else {
		_ = err
	}
	// load backdrop/background image
	if backdropPath.Valid && backdropPath.String != "" {
		fullBackdropPath := backdropPath.String
		if !filepath.IsAbs(fullBackdropPath) {
			fullBackdropPath = filepath.Join(a.configDir, fullBackdropPath)
		}
		if data, err := os.ReadFile(fullBackdropPath); err == nil {
			state.Backdrop = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
		}
	} else {
		bgPath := filepath.Join(a.configDir, "posters", libType, "backgrounds", id+".jpg")
		if data, err := os.ReadFile(bgPath); err == nil {
			state.Backdrop = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
		}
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

func (a *App) SetContext(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) ToggleFullscreen() {
	if a.ctx == nil {
		return
	}
	if runtime.WindowIsFullscreen(a.ctx) {
		runtime.WindowUnfullscreen(a.ctx)
	} else {
		runtime.WindowFullscreen(a.ctx)
	}
}

func (a *App) Close() {
	os.Exit(0)
}
