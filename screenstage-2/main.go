package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"screenstage-2/sdk"
)

const (
	defaultPort = 9890
)

var (
	port        int
	metadataDB  *sql.DB
	settingsDB  *sql.DB
	dataDir     string
	httpClient  = &http.Client{Timeout: 300 * time.Second}
	token       string
	server      *sdk.Server
	syncMu      sync.Mutex
	syncRunning bool
	syncPercent int
	syncMessage string
)

type Config struct {
	JellyfinURL      string            `json:"jellyfinUrl"`
	APIKey           string            `json:"apiKey"`
	UserID           string            `json:"userId"`
	MovieLibraries   []string          `json:"movieLibrary"`
	ThreeDLibraries  []string          `json:"threeDLibrary"`
	SyncInterval     int               `json:"syncInterval"`
	Assignments      map[string]string `json:"assignments"`
	PlaybackUsers    string            `json:"playbackUsers"`
	PlaybackDevices  string            `json:"playbackDevices"`
}

func init() {
	dataDir = sdk.ConfigDirectory()
	os.MkdirAll(dataDir, 0750)
	os.Chmod(dataDir, 0755)
	os.MkdirAll(filepath.Join(dataDir, "posters"), 0755)
	os.Chmod(filepath.Join(dataDir, "posters"), 0755)
	os.MkdirAll(filepath.Join(dataDir, "people"), 0755)
	// backgrounds folders for backdrop images
	for _, t := range []string{"movies", "3d-movies"} {
		os.MkdirAll(filepath.Join(dataDir, "posters", t, "backgrounds"), 0755)
		// actor images folder
		os.MkdirAll(filepath.Join(dataDir, "posters", t, "actors"), 0755)
	}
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
		port = defaultPort
	}
	token = os.Getenv("KIOSK_PLUGIN_TOKEN")
}

type displaySlot struct {
	screen      string
	library     string
	movieID     string
	assignedAt  time.Time
	lastSeen    time.Time
}

var (
	displayMu     sync.Mutex
	displaySlots  = map[string]*displaySlot{}
	displayPending = map[string]string{}
	displayPendingAt = map[string]time.Time{}
)

func syncEnabled() bool { return getSetting("syncEnabled", "false") == "true" }
func syncAvoidDuplicates() bool { return getSetting("syncAvoidDuplicates", "true") == "true" }
func syncShowSeries() bool { return getSetting("syncShowSeries", "true") == "true" }
func syncShowRelated() bool { return getSetting("syncShowRelated", "false") == "true" }

func posterDurationSetting() time.Duration {
	v := getSetting("uiPosterDuration", "60")
	n, _ := strconv.Atoi(v)
	if n <= 0 { n = 60 }
	return time.Duration(n) * time.Second
}

func baseTitle(title string) string {
	t := strings.TrimSpace(title)
	// remove trailing year in parens
	t = regexp.MustCompile(`\s*\(\d{4}\)\s*$`).ReplaceAllString(t, "")
	// remove trailing part indicators
	t = regexp.MustCompile(`(?i)\s*(part\s*)?([ivx]+|\d+)\s*$`).ReplaceAllString(t, "")
	return strings.TrimSpace(t)
}

func randomMovieID(library string) string {
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "metadata.db"))
	if err != nil { return "" }
	defer db.Close()
	db.Exec("PRAGMA busy_timeout=5000")
	var id string
	err = db.QueryRow(`SELECT id FROM movies WHERE library_type=? ORDER BY RANDOM() LIMIT 1`, library).Scan(&id)
	if err != nil { return "" }
	return id
}

func movieTitle(id string) string {
	db, _ := sql.Open("sqlite", filepath.Join(dataDir, "metadata.db"))
	if db == nil { return "" }
	defer db.Close()
	db.Exec("PRAGMA busy_timeout=5000")
	var t string
	db.QueryRow(`SELECT title FROM movies WHERE id=?`, id).Scan(&t)
	return t
}

func seriesSiblings(primaryID, library string) []string {
	title := movieTitle(primaryID)
	if title == "" { return nil }
	base := baseTitle(title)
	if base == "" || base == title { 
		// still allow exact base matches
	}
	db, _ := sql.Open("sqlite", filepath.Join(dataDir, "metadata.db"))
	if db == nil { return nil }
	defer db.Close()
	db.Exec("PRAGMA busy_timeout=5000")
	out := []string{}
	var id string
	var rowTitle string
	rows2, _ := db.Query(`SELECT id, title FROM movies WHERE library_type=? AND id<>?`, library, primaryID)
	if rows2 == nil { return out }
	defer rows2.Close()
	for rows2.Next() {
		if err := rows2.Scan(&id, &rowTitle); err == nil {
			if baseTitle(rowTitle) == base {
				out = append(out, id)
			}
		}
	}
	return out
}

func relatedMovies(primaryID, library string) []string {
	db, _ := sql.Open("sqlite", filepath.Join(dataDir, "metadata.db"))
	if db == nil { return nil }
	defer db.Close()
	db.Exec("PRAGMA busy_timeout=5000")
	var relatedJSON sql.NullString
	db.QueryRow(`SELECT related_ids FROM movies WHERE id=?`, primaryID).Scan(&relatedJSON)
	if !relatedJSON.Valid || relatedJSON.String == "" { return nil }
	var ids []string
	if err := json.Unmarshal([]byte(relatedJSON.String), &ids); err != nil { return nil }
	// filter to same library/exist
	out := []string{}
	for _, rid := range ids {
		var cnt int
		db.QueryRow(`SELECT COUNT(*) FROM movies WHERE id=? AND library_type=?`, rid, library).Scan(&cnt)
		if cnt > 0 { out = append(out, rid) }
	}
	return out
}

func pickDisplayMovie(screen, library string) string {
	displayMu.Lock()
	defer displayMu.Unlock()
	now := time.Now()
	slot, ok := displaySlots[screen]
	if !ok {
		slot = &displaySlot{screen: screen}
		displaySlots[screen] = slot
	}
	slot.library = library
	slot.lastSeen = now

	posterDur := posterDurationSetting()

	// pending assignment?
	if pid, ok := displayPending[screen]; ok {
		if t, ok2 := displayPendingAt[screen]; ok2 && now.Sub(t) < posterDur {
			delete(displayPending, screen)
			delete(displayPendingAt, screen)
			slot.movieID = pid
			slot.assignedAt = now
			return pid
		}
		delete(displayPending, screen)
		delete(displayPendingAt, screen)
	}

	// sync disabled: just random avoiding duplicates maybe
	if !syncEnabled() {
		id := randomMovieID(library)
		if syncAvoidDuplicates() {
			taken := map[string]bool{}
			for s, sl := range displaySlots {
				if s == screen { continue }
				if now.Sub(sl.assignedAt) < posterDur { taken[sl.movieID] = true }
			}
			// try a few times
			for i := 0; i < 5 && taken[id]; i++ {
				id = randomMovieID(library)
			}
		}
		slot.movieID = id
		slot.assignedAt = now
		return id
	}

	// taken set
	taken := map[string]bool{}
	if syncAvoidDuplicates() {
		for s, sl := range displaySlots {
			if s == screen { continue }
			if now.Sub(sl.assignedAt) < posterDur { taken[sl.movieID] = true }
		}
	}

	// candidate primary
	primary := ""
	for i := 0; i < 10; i++ {
		cand := randomMovieID(library)
		if cand == "" { break }
		if !taken[cand] { primary = cand; break }
	}
	if primary == "" { primary = randomMovieID(library) }

	// build group of additional movies
	group := []string{}
	if syncShowSeries() {
		group = append(group, seriesSiblings(primary, library)...)
	}
	if syncShowRelated() {
		group = append(group, relatedMovies(primary, library)...)
	}
	// dedupe group
	seen := map[string]bool{primary: true}
	uniq := []string{}
	for _, g := range group {
		if g == primary || seen[g] || taken[g] { continue }
		seen[g] = true
		uniq = append(uniq, g)
	}

	// active screens
	activeScreens := []string{}
	for s, sl := range displaySlots {
		if now.Sub(sl.lastSeen) < 2*posterDur || s == screen {
			activeScreens = append(activeScreens, s)
		}
	}
	if len(activeScreens) < 1 { activeScreens = []string{screen} }

	// assign extras to other screens
	otherScreens := []string{}
	for _, s := range activeScreens {
		if s != screen { otherScreens = append(otherScreens, s) }
	}
	n := len(otherScreens)
	if n > len(uniq) { n = len(uniq) }
	for i := 0; i < n; i++ {
		displayPending[otherScreens[i]] = uniq[i]
		displayPendingAt[otherScreens[i]] = now
	}

	slot.movieID = primary
	slot.assignedAt = now
	return primary
}


func main() {
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		log.Fatal(err)
	}
	var err error
	metadataDB, err = sql.Open("sqlite", filepath.Join(dataDir, "metadata.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer metadataDB.Close()
	metadataDB.Exec("PRAGMA journal_mode=WAL")
	metadataDB.Exec("PRAGMA busy_timeout=5000")
	schema := `CREATE TABLE IF NOT EXISTS movies (id TEXT PRIMARY KEY, library_id TEXT NOT NULL, library_type TEXT NOT NULL, title TEXT NOT NULL, tagline TEXT, overview TEXT, year INTEGER, official_rating TEXT, studio TEXT, actors_json TEXT, runtime_ticks INTEGER, poster_path TEXT, backdrop_path TEXT, logo_path TEXT, clearart_path TEXT, actor_images TEXT, related_ids TEXT, directors_json TEXT, director_images TEXT, is_3d INTEGER NOT NULL DEFAULT 0, video_3d_format TEXT, aspect_ratio TEXT, audio_format TEXT, media_type TEXT, has_2d INTEGER NOT NULL DEFAULT 0, has_3d INTEGER NOT NULL DEFAULT 0, community_rating REAL, last_synced INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, item_id TEXT, position_ticks INTEGER, runtime_ticks INTEGER, is_paused INTEGER, last_updated INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sync_log (id INTEGER PRIMARY KEY AUTOINCREMENT, started_at INTEGER, completed_at INTEGER, items_synced INTEGER, posters_downloaded INTEGER, status TEXT, error TEXT);
CREATE TABLE IF NOT EXISTS now_playing (id TEXT, title TEXT, poster_path TEXT, user_name TEXT, device_name TEXT, client TEXT, started_at INTEGER, duration INTEGER, is_paused INTEGER, is_transcoding INTEGER, play_method TEXT);`
	if _, err := metadataDB.Exec(schema); err != nil {
		log.Fatal(err)
	}
	// migrate: add backdrop_path column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN backdrop_path TEXT")
	// migrate: add is_3d column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN is_3d INTEGER NOT NULL DEFAULT 0")
	// migrate: add video_3d_format column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN video_3d_format TEXT")
	// migrate: add aspect_ratio column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN aspect_ratio TEXT")
	// migrate: add audio_format column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN audio_format TEXT")
	// migrate: add media_type column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN media_type TEXT")
	// migrate: add has_2d column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN has_2d INTEGER NOT NULL DEFAULT 0")
	// migrate: add has_3d column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN has_3d INTEGER NOT NULL DEFAULT 0")
	// migrate: add community_rating column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN community_rating REAL")
	// migrate: add logo_path column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN logo_path TEXT")
	// migrate: add clearart_path column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN clearart_path TEXT")
	// migrate: add actor_images column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN actor_images TEXT")
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN overview TEXT")
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN related_ids TEXT")
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN directors_json TEXT")
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN director_images TEXT")
	// migrate: add logo_path column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN logo_path TEXT")
	// migrate: add clearart_path column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN clearart_path TEXT")
	// migrate: add actor_images column if missing
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN actor_images TEXT")
	metadataDB.Exec("ALTER TABLE movies ADD COLUMN related_ids TEXT")

	// settings database (ScreenStage.db) with per-service tables
	settingsDB, err = sql.Open("sqlite", filepath.Join(dataDir, "ScreenStage.db"))
	if err != nil {
		log.Fatal(err)
	}
	// do not close; global
	settingsSchema := `CREATE TABLE IF NOT EXISTS jellyfin (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS plex (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS emby (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS kodi (key TEXT PRIMARY KEY, value TEXT NOT NULL);`
	if _, err := settingsDB.Exec(settingsSchema); err != nil {
		log.Fatal(err)
	}

	ctx := sdk.Context{Name: "screenstage-2", DataDirectory: dataDir}
	plugin := &screenstagePlugin{}
	_ = plugin.OnLoad(ctx)

	handler := newHandler(plugin, ctx)
	// v2 handshake endpoint
	if m, ok := handler.(*http.ServeMux); ok {
		m.HandleFunc("/__meta", func(w http.ResponseWriter, r *http.Request) {
			if token != "" && r.Header.Get("kiosk-token") != token {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("kiosk-token", token)
			w.Header().Set("Content-Type", "application/json")
			// load manifest from plugin root
			root := os.Getenv("KIOSK_PLUGIN_ROOT")
			if root == "" {
				root = filepath.Dir(os.Args[0])
			}
			manifestBytes, _ := os.ReadFile(filepath.Join(root, "manifest.json"))
			var manifest map[string]any
			json.Unmarshal(manifestBytes, &manifest)
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "manifest": manifest})
		})
	}
	// ensure every response carries the kiosk token expected by the manager
	origHandler := handler
	handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			w.Header().Set("kiosk-token", token)
		}
		origHandler.ServeHTTP(w, r)
	})
	httpServer := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: handler}
	go func() {
		time.Sleep(3 * time.Second)
		spawnDisplays()
	}()
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			sessions()
		}
	}()
	go func() {
		c := config()
		interval := time.Duration(c.SyncInterval) * time.Second
		if interval < time.Hour {
			interval = time.Hour
		}
		if interval > 24*time.Hour {
			interval = 24 * time.Hour
		}
		// check if last sync was missed (more than 24h ago)
		lastSync := lastSyncTime()
		if lastSync.IsZero() || time.Since(lastSync) > 24*time.Hour {
			log.Println("last sync missed or never run, syncing now")
			if err := syncData(); err != nil {
				log.Println("sync error:", err)
			}
			sessions()
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			if err := syncData(); err != nil {
				log.Println("sync error:", err)
			}
			sessions()
		}
	}()
	log.Printf("ScreenStage 2 listening on %d", port)
	if err := httpServer.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

type screenstagePlugin struct{}

func (p *screenstagePlugin) OnLoad(ctx sdk.Context) error { return nil }
func (p *screenstagePlugin) OnUnload() error              { return nil }
func (p *screenstagePlugin) Info() sdk.Info              { return sdk.Info{Status: "running"} }
func (p *screenstagePlugin) API(op string, req sdk.Request) (any, error) {
	switch op {
	case "settings":
		if req.Params != nil {
			// POST handling done in HTTP layer; API called without params returns config
		}
		return config(), nil
	case "libraries":
		return librariesWith(config()), nil
	case "status":
		return status(), nil
	default:
		return map[string]any{"error": "unknown operation"}, nil
	}
}

func config() Config {
	c := Config{SyncInterval: 21600, Assignments: map[string]string{}}
	c.JellyfinURL = normalizeJellyfinURL(getSetting("jellyfinUrl", ""))
	c.APIKey = getSetting("apiKey", "")
	c.UserID = getSetting("userId", "")
	// movieLibrary / threeDLibrary may be stored as a single string or a JSON array
	parseLibs := func(key string) []string {
		v := getSetting(key, "")
		v = strings.TrimSpace(v)
		if v == "" {
			return []string{}
		}
		if strings.HasPrefix(v, "[") {
			var arr []string
			if err := json.Unmarshal([]byte(v), &arr); err == nil {
				return arr
			}
		}
		return []string{v}
	}
	c.MovieLibraries = parseLibs("movieLibrary")
	c.ThreeDLibraries = parseLibs("threeDLibrary")
	if v := getSetting("syncInterval", "21600"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.SyncInterval = n
		}
	}
	if v := getSetting("assignments", "{}"); v != "" {
		_ = json.Unmarshal([]byte(v), &c.Assignments)
	}
	if c.Assignments == nil {
		c.Assignments = map[string]string{}
	}
	c.PlaybackUsers = getSetting("playbackUsers", "")
	c.PlaybackDevices = getSetting("playbackDevices", "")
	return c
}

func getSetting(key, fallback string) string {
	var v string
	err := settingsDB.QueryRow("SELECT value FROM jellyfin WHERE key=?", key).Scan(&v)
	if err != nil {
		return fallback
	}
	return v
}

func normalizeJellyfinURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		if strings.HasPrefix(raw, "localhost") || strings.HasPrefix(raw, "127.") || strings.Contains(raw, ":") {
			raw = "http://" + raw
		} else {
			raw = "https://" + raw
		}
	}
	return strings.TrimRight(raw, "/")
}

func setSetting(key, value string) {
	if key == "jellyfinUrl" {
		value = normalizeJellyfinURL(value)
	}
	settingsDB.Exec("INSERT OR REPLACE INTO jellyfin(key,value) VALUES(?,?)", key, value)
}

func jfBase() string {
	c := config()
	return strings.TrimRight(c.JellyfinURL, "/")
}

func jfHeaders() http.Header {
	c := config()
	h := http.Header{}
	h.Set("X-Emby-Authorization", fmt.Sprintf("MediaBrowser Client=ScreenStage 2, Device=Kiosk Manager, DeviceId=screenstage-2, Version=1.0.0, Token=%s", c.APIKey))
	return h
}

func httpGet(path string) ([]byte, error) {
	return httpGetWith(config(), path)
}

func httpGetWith(c Config, path string) ([]byte, error) {
	if c.JellyfinURL == "" || c.APIKey == "" || c.UserID == "" {
		return nil, fmt.Errorf("configure Jellyfin first")
	}
	base := strings.TrimRight(c.JellyfinURL, "/")
	u := base + path
	req, _ := http.NewRequest("GET", u, nil)
	req.Header = http.Header{}
	authHeader := fmt.Sprintf("MediaBrowser Client=ScreenStage 2, Device=Kiosk Manager, DeviceId=screenstage-2, Version=1.0.0, Token=%s", c.APIKey)
	req.Header.Set("Authorization", authHeader)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, string(b))
	}
	return b, nil
}

func detectAudioFormat(item map[string]any) string {
	streams, ok := item["MediaStreams"].([]any)
	if !ok {
		return ""
	}
	// find default audio stream first
	var defaultStream map[string]any
	var firstAudio map[string]any
	for _, s := range streams {
		sm, ok := s.(map[string]any)
		if !ok || sm["Type"] != "Audio" {
			continue
		}
		if firstAudio == nil {
			firstAudio = sm
		}
		if isDefault, _ := sm["IsDefault"].(bool); isDefault {
			defaultStream = sm
			break
		}
	}
	sm := defaultStream
	if sm == nil {
		sm = firstAudio
	}
	if sm == nil {
		return ""
	}
	codec, _ := sm["Codec"].(string)
	codec = strings.ToLower(codec)
	channels, _ := sm["Channels"].(float64)
	spatial, _ := sm["AudioSpatialFormat"].(string)
	profile, _ := sm["Profile"].(string)
	profile = strings.ToLower(profile)
	title, _ := sm["DisplayTitle"].(string)

		// Dolby Atmos
		if spatial == "DolbyAtmos" {
			return "Dolby Atmos"
		}
		// DTS:X
		if spatial == "DTSX" {
			return "DTS_X"
		}
		// Auro-3D (check profile or title)
		if strings.Contains(strings.ToLower(title), "auro") {
			return "Auro-3D"
		}
		// DTS-HD Master Audio
		if codec == "dts" && strings.Contains(profile, "dts-hd ma") {
			return "DTS-HD Master Audio"
		}
		// DTS
		if codec == "dts" {
			return "DTS"
		}
		// Dolby Digital 7.1
		if codec == "ac3" && channels >= 8 {
			return "Dolby Digital 7.1"
		}
		// Dolby Digital 5.1
		if codec == "ac3" && channels >= 6 {
			return "Dolby Digital 5.1"
		}
		// eac3 (Dolby Digital Plus)
		if codec == "eac3" {
			if channels >= 8 {
				return "Dolby Digital 7.1"
			}
			if spatial == "DolbyAtmos" {
				return "Dolby Atmos"
			}
			return "Dolby Digital 5.1"
		}
		// truehd
		if codec == "truehd" {
			if spatial == "DolbyAtmos" {
				return "Dolby Atmos"
			}
			return "Dolby Digital 7.1"
		}
		// Mono
		if channels <= 1 {
			return "Mono 1.0"
		}
		// Stereo
		if channels <= 2 {
			return "Stereo 2.0"
		}
		// Default for multi-channel
		if channels >= 6 {
			return "Dolby Digital 5.1"
		}
		return "Stereo 2.0"
}

func syncData() error {
	started := time.Now().UnixMilli()
	count := 0
	posters := 0
	c := config()
	libraries := []struct {
		id  string
		typ string
	}{}
	for _, id := range c.MovieLibraries {
		libraries = append(libraries, struct {
			id  string
			typ string
		}{id, "movies"})
	}
	for _, id := range c.ThreeDLibraries {
		libraries = append(libraries, struct {
			id  string
			typ string
		}{id, "3d-movies"})
	}

	syncMu.Lock()
	syncRunning = true
	syncPercent = 0
	syncMessage = "Starting sync..."
	syncMu.Unlock()

	type pendingItem struct {
		lib  struct {
			id  string
			typ string
		}
		item map[string]any
	}
	var pending []pendingItem
	var lastErr error

	// First pass: fetch all items
	for _, lib := range libraries {
		if lib.id == "" {
			continue
		}
		syncMu.Lock()
		syncMessage = "Fetching library " + lib.id + "..."
		syncMu.Unlock()
		startIndex := 0
		pageLimit := 50
		for {
			b, err := httpGet(fmt.Sprintf("/Users/%s/Items?ParentId=%s&Recursive=true&IncludeItemTypes=Movie&Fields=Overview,People,Studios,OfficialRating,RunTimeTicks,Taglines,ProductionYear,ImageTags,BackdropImageTags,Video3DFormat,Width,Height,CommunityRating&Limit=%d&StartIndex=%d", c.UserID, lib.id, pageLimit, startIndex))
			if err != nil {
				lastErr = err
				break
			}
			var data struct {
				Items []map[string]any `json:"Items"`
			}
			if err := json.Unmarshal(b, &data); err != nil {
				lastErr = err
				break
			}
			if len(data.Items) == 0 {
				break
			}
			for _, item := range data.Items {
				pending = append(pending, pendingItem{lib: lib, item: item})
			}
			startIndex += len(data.Items)
			if len(data.Items) < pageLimit {
				break
			}
		}
	}

	total := len(pending)
	if total == 0 {
		total = 1
	}

	// Second pass: process items with progress
	for i, pnd := range pending {
		lib := pnd.lib
		item := pnd.item
		id, _ := item["Id"].(string)
		posterPath := filepath.Join(dataDir, "posters", lib.typ, id+".jpg")
		if _, err := os.Stat(posterPath); os.IsNotExist(err) {
			if _, ok := item["ImageTags"].(map[string]any)["Primary"]; ok {
				imgURL := fmt.Sprintf("%s/Items/%s/Images/Primary?api_key=%s&quality=90", strings.TrimRight(c.JellyfinURL, "/"), id, c.APIKey)
				resp, err := httpClient.Get(imgURL)
				if err == nil {
					os.MkdirAll(filepath.Join(dataDir, "posters", lib.typ), 0755)
					f, err := os.Create(posterPath)
					if err == nil {
						io.Copy(f, resp.Body)
						f.Close()
						posters++
					}
					resp.Body.Close()
				}
			}
		}
		// download backdrop/background image if missing
		backdropPath := filepath.Join(dataDir, "posters", lib.typ, "backgrounds", id+".jpg")
		if _, err := os.Stat(backdropPath); os.IsNotExist(err) {
			if tags, ok := item["BackdropImageTags"].([]any); ok && len(tags) > 0 {
				bgURL := fmt.Sprintf("%s/Items/%s/Images/Backdrop?api_key=%s&quality=70&maxWidth=1920", strings.TrimRight(c.JellyfinURL, "/"), id, c.APIKey)
				resp, err := httpClient.Get(bgURL)
				if err == nil && resp.StatusCode == 200 {
					os.MkdirAll(filepath.Join(dataDir, "posters", lib.typ, "backgrounds"), 0755)
					f, err := os.Create(backdropPath)
					if err == nil {
						io.Copy(f, resp.Body)
						f.Close()
					}
					resp.Body.Close()
				} else if resp != nil {
					resp.Body.Close()
				}
			}
		}
		// download logo image if missing
		logoPath := filepath.Join(dataDir, "posters", lib.typ, "logos", id+".png")
		if _, err := os.Stat(logoPath); os.IsNotExist(err) {
			if _, ok := item["ImageTags"].(map[string]any)["Logo"]; ok {
				logoURL := fmt.Sprintf("%s/Items/%s/Images/Logo?api_key=%s&quality=90", strings.TrimRight(c.JellyfinURL, "/"), id, c.APIKey)
				resp, err := httpClient.Get(logoURL)
				if err == nil && resp.StatusCode == 200 {
					os.MkdirAll(filepath.Join(dataDir, "posters", lib.typ, "logos"), 0755)
					f, err := os.Create(logoPath)
					if err == nil {
						io.Copy(f, resp.Body)
						f.Close()
					}
					resp.Body.Close()
				} else if resp != nil {
					resp.Body.Close()
				}
			} else {
				logoPath = ""
			}
		}
		// download clearart (Art) image if missing
		clearartPath := filepath.Join(dataDir, "posters", lib.typ, "clearart", id+".png")
		if _, err := os.Stat(clearartPath); os.IsNotExist(err) {
			if _, ok := item["ImageTags"].(map[string]any)["Art"]; ok {
				artURL := fmt.Sprintf("%s/Items/%s/Images/Art?api_key=%s&quality=90", strings.TrimRight(c.JellyfinURL, "/"), id, c.APIKey)
				resp, err := httpClient.Get(artURL)
				if err == nil && resp.StatusCode == 200 {
					os.MkdirAll(filepath.Join(dataDir, "posters", lib.typ, "clearart"), 0755)
					f, err := os.Create(clearartPath)
					if err == nil {
						io.Copy(f, resp.Body)
						f.Close()
					}
					resp.Body.Close()
				} else if resp != nil {
					resp.Body.Close()
				}
			} else {
				clearartPath = ""
			}
		}
		// download actor/actress and director images to config/people/
		actorImages := []string{}
		directorImages := []string{}
		if people, ok := item["People"].([]any); ok {
			os.MkdirAll(filepath.Join(dataDir, "people"), 0755)
			for _, p := range people {
				pm, _ := p.(map[string]any)
				t, _ := pm["Type"].(string)
				if t == "Actor" || t == "Actress" || t == "Director" {
					if _, ok := pm["Name"].(string); ok {
						if actorID, ok := pm["Id"].(string); ok {
							actorPath := filepath.Join(dataDir, "people", actorID+".jpg")
							if _, err := os.Stat(actorPath); os.IsNotExist(err) {
								actorURL := fmt.Sprintf("%s/Items/%s/Images/Primary?api_key=%s&quality=90", strings.TrimRight(c.JellyfinURL, "/"), actorID, c.APIKey)
								resp, err := httpClient.Get(actorURL)
								if err == nil && resp.StatusCode == 200 {
									f, err := os.Create(actorPath)
									if err == nil {
										io.Copy(f, resp.Body)
										f.Close()
									}
									resp.Body.Close()
								} else if resp != nil {
									resp.Body.Close()
								}
							}
							if t == "Actor" || t == "Actress" {
								actorImages = append(actorImages, actorPath)
							} else if t == "Director" {
								directorImages = append(directorImages, actorPath)
							}
						}
					}
				}
			}
		}
		// fetch similar/related items from Jellyfin
		relatedIDs := []string{}
		if b, err := httpGetWith(c, fmt.Sprintf("/Items/%s/Similar?UserId=%s&Limit=8", id, c.UserID)); err == nil {
			var resp map[string]any
			if json.Unmarshal(b, &resp) == nil {
				if items, ok := resp["Items"].([]any); ok {
					for _, it := range items {
						if m, ok := it.(map[string]any); ok {
							if rid, ok := m["Id"].(string); ok && rid != id {
								relatedIDs = append(relatedIDs, rid)
							}
						}
					}
				}
			}
		}
		relatedIDsJSON, _ := json.Marshal(relatedIDs)
		actorImagesJSON, _ := json.Marshal(actorImages)
	directorImagesJSON, _ := json.Marshal(directorImages)
		// actors and directors lists (names)
		actors := []string{}
		directors := []string{}
		if people, ok := item["People"].([]any); ok {
			for _, p := range people {
				pm, _ := p.(map[string]any)
				t, _ := pm["Type"].(string)
				if t == "Actor" || t == "Actress" {
					if name, ok := pm["Name"].(string); ok {
						actors = append(actors, name)
						if len(actors) >= 5 { break }
					}
				} else if t == "Director" {
					if name, ok := pm["Name"].(string); ok {
						directors = append(directors, name)
					}
				}
			}
		}
		actorsJSON, _ := json.Marshal(actors)
	directorsJSON, _ := json.Marshal(directors)
		// make logo/clearart paths relative if files don't exist
		if _, err := os.Stat(logoPath); err != nil {
			logoPath = ""
		}
		if _, err := os.Stat(clearartPath); err != nil {
			clearartPath = ""
		}
		tagline := ""
		if tags, ok := item["Taglines"].([]any); ok && len(tags) > 0 {
			tagline, _ = tags[0].(string)
		}
		overview, _ := item["Overview"].(string)
		if tagline == "" {
			tagline = overview
		}
		studio := ""
		if studios, ok := item["Studios"].([]any); ok && len(studios) > 0 {
			if sm, ok := studios[0].(map[string]any); ok {
				studio, _ = sm["Name"].(string)
			}
		}
		title, _ := item["Name"].(string)
		if title == "" {
			title = "Untitled"
		}
		year := 0
		if y, ok := item["ProductionYear"].(float64); ok {
			year = int(y)
		}
		rating, _ := item["OfficialRating"].(string)
		runtime := int64(0)
		if rt, ok := item["RunTimeTicks"].(float64); ok {
			runtime = int64(rt)
		}
		is3D := 0
		if lib.typ == "3d-movies" {
			is3D = 1
		}
		video3DFormat, _ := item["Video3DFormat"].(string)
		if video3DFormat == "None" {
			video3DFormat = ""
		}
		// fetch MediaStreams via PlaybackInfo for audio format
		audioFormat := ""
		if b2, err := httpGet(fmt.Sprintf("/Items/%s/PlaybackInfo?UserId=%s", id, c.UserID)); err == nil {
			var info map[string]any
			if json.Unmarshal(b2, &info) == nil {
				if sources, ok := info["MediaSources"].([]any); ok && len(sources) > 0 {
					if sm, ok := sources[0].(map[string]any); ok {
						if streams, ok := sm["MediaStreams"].([]any); ok {
							item2 := map[string]any{"MediaStreams": streams}
							audioFormat = detectAudioFormat(item2)
							if audioFormat == "" {
								log.Printf("detectAudioFormat returned empty for %s", id)
							}
						} else {
							log.Printf("no MediaStreams for %s", id)
						}
					} else {
						log.Printf("MediaSources[0] not map for %s", id)
					}
				} else {
					log.Printf("no MediaSources for %s", id)
				}
			} else {
				log.Printf("json unmarshal failed for %s: %v", id, err)
			}
		} else {
			log.Printf("httpGet PlaybackInfo failed for %s: %v", id, err)
		}
		// calculate aspect ratio from width/height
		aspectRatio := ""
		if w, ok := item["Width"].(float64); ok && w > 0 {
			if h, ok := item["Height"].(float64); ok && h > 0 {
				ratio := w / h
				// round to nearest common aspect ratio
				candidates := []float64{1.25, 1.33, 1.43, 1.56, 1.66, 1.78, 1.85, 2.00, 2.33, 2.39, 2.76}
				best := candidates[0]
				bestDiff := 999.0
				for _, c := range candidates {
					diff := ratio - c
					if diff < 0 {
						diff = -diff
					}
					if diff < bestDiff {
						bestDiff = diff
						best = c
					}
				}
				aspectRatio = fmt.Sprintf("%.2f", best)
			}
		}
		mediaType, _ := item["Type"].(string)
		if mediaType == "" {
			mediaType = "Movie"
		}
		communityRating := 0.0
		if cr, ok := item["CommunityRating"].(float64); ok {
			communityRating = cr
		}
		metadataDB.Exec(`INSERT OR REPLACE INTO movies(id,library_id,library_type,title,tagline,overview,year,official_rating,studio,actors_json,runtime_ticks,poster_path,backdrop_path,logo_path,clearart_path,actor_images,related_ids,directors_json,director_images,is_3d,video_3d_format,aspect_ratio,audio_format,media_type,has_2d,has_3d,community_rating,last_synced) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, lib.id, lib.typ, title, tagline, overview, year, rating, studio, string(actorsJSON), runtime, posterPath, backdropPath, logoPath, clearartPath, string(actorImagesJSON), string(relatedIDsJSON), string(directorsJSON), string(directorImagesJSON), is3D, video3DFormat, aspectRatio, audioFormat, mediaType, 0, 0, communityRating, time.Now().UnixMilli())
		count++
		syncMu.Lock()
		syncPercent = (i + 1) * 100 / total
		syncMessage = fmt.Sprintf("Synced %d/%d items", i+1, total)
		syncMu.Unlock()
	}

	// cross-reference: mark movies that exist in both 2D and 3D libraries
	metadataDB.Exec("UPDATE movies SET has_2d=0, has_3d=0")
	metadataDB.Exec(`UPDATE movies SET has_2d=1 WHERE title IN (SELECT title FROM movies WHERE library_type='movies')`)
	metadataDB.Exec(`UPDATE movies SET has_3d=1 WHERE title IN (SELECT title FROM movies WHERE library_type='3d-movies')`)

	status := "completed"
	errStr := ""
	if lastErr != nil {
		status = "failed"
		errStr = lastErr.Error()
	}
	metadataDB.Exec("INSERT INTO sync_log(started_at,completed_at,items_synced,posters_downloaded,status,error) VALUES(?,?,?,?,?,?)",
		started, time.Now().UnixMilli(), count, posters, status, errStr)
	syncMu.Lock()
	syncRunning = false
	syncPercent = 100
	if lastErr != nil {
		syncMessage = "Failed: " + lastErr.Error()
	} else {
		syncMessage = fmt.Sprintf("Completed: %d items, %d posters", count, posters)
	}
	syncMu.Unlock()
	if lastErr != nil {
		return lastErr
	}
	return nil
}

func sessions() {
	c := config()
	if c.JellyfinURL == "" || c.APIKey == "" || c.UserID == "" {
		return
	}
	b, err := httpGet("/Sessions")
	if err != nil {
		return
	}
	var data []map[string]any
	if err := json.Unmarshal(b, &data); err != nil {
		return
	}
	metadataDB.Exec("DELETE FROM sessions")
	metadataDB.Exec("DELETE FROM now_playing")
	var nowPlayingID, nowPlayingTitle, nowPlayingPoster string
	var nowPlayingRuntime int64
	var nowPlayingUser, nowPlayingDevice, nowPlayingClient, nowPlayingMethod string
	var nowPlayingPaused, nowPlayingTranscoding int
	// optional filters
	userFilter := []string{}
	deviceFilter := []string{}
	if v := strings.TrimSpace(getSetting("playbackUsers", "")); v != "" {
		for _, p := range strings.Split(v, ",") {
			userFilter = append(userFilter, strings.TrimSpace(p))
		}
	}
	if v := strings.TrimSpace(getSetting("playbackDevices", "")); v != "" {
		for _, p := range strings.Split(v, ",") {
			deviceFilter = append(deviceFilter, strings.TrimSpace(p))
		}
	}
	for _, s := range data {
		now, _ := s["NowPlayingItem"].(map[string]any)
		if now == nil {
			continue
		}
		userName, _ := s["UserName"].(string)
		deviceName, _ := s["DeviceName"].(string)
		if len(userFilter) > 0 && !contains(userFilter, userName) {
			continue
		}
		if len(deviceFilter) > 0 && !contains(deviceFilter, deviceName) {
			continue
		}
		id, _ := s["Id"].(string)
		itemID, _ := now["Id"].(string)
		runtime := int64(0)
		if rt, ok := now["RunTimeTicks"].(float64); ok {
			runtime = int64(rt)
		}
		pos := int64(0)
		paused := 0
		if ps, ok := s["PlayState"].(map[string]any); ok {
			if p, ok := ps["PositionTicks"].(float64); ok {
				pos = int64(p)
			}
			if ip, ok := ps["IsPaused"].(bool); ok && ip {
				paused = 1
			}
		}
		metadataDB.Exec("INSERT INTO sessions VALUES(?,?,?,?,?,?)", id, itemID, pos, runtime, paused, time.Now().UnixMilli())
		if nowPlayingID == "" && paused == 0 {
			nowPlayingID = itemID
			nowPlayingTitle, _ = now["Name"].(string)
			nowPlayingRuntime = runtime
			nowPlayingUser, _ = s["UserName"].(string)
			nowPlayingDevice, _ = s["DeviceName"].(string)
			nowPlayingClient, _ = s["Client"].(string)
			nowPlayingPaused = paused
			if ps, ok := s["PlayState"].(map[string]any); ok {
				if ip, ok := ps["IsPaused"].(bool); ok && ip {
					nowPlayingPaused = 1
				}
			}
			nowPlayingTranscoding = 0
			if pm, _ := s["PlayMethod"].(string); pm == "Transcode" {
				nowPlayingTranscoding = 1
			}
			nowPlayingMethod, _ = s["PlayMethod"].(string)
			// lookup poster path
			var poster string
			metadataDB.QueryRow("SELECT poster_path FROM movies WHERE id=?", itemID).Scan(&poster)
			nowPlayingPoster = poster
		}
	}
	if nowPlayingID != "" {
		metadataDB.Exec("INSERT INTO now_playing(id,title,poster_path,user_name,device_name,client,started_at,duration,is_paused,is_transcoding,play_method) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
			nowPlayingID, nowPlayingTitle, nowPlayingPoster, nowPlayingUser, nowPlayingDevice, nowPlayingClient, time.Now().UnixMilli(), nowPlayingRuntime/10000, nowPlayingPaused, nowPlayingTranscoding, nowPlayingMethod)
	}
}

func displayItem(screen string) map[string]any {
	c := config()
	// session
	row := metadataDB.QueryRow(`SELECT s.id, s.item_id, s.position_ticks, s.runtime_ticks, s.is_paused, i.id, i.library_type, i.title, i.tagline, i.actors_json, i.studio, i.official_rating FROM sessions s JOIN movies i ON i.id=s.item_id WHERE s.is_paused=0 ORDER BY s.last_updated DESC LIMIT 1`)
	var sid, itemID string
	var pos, runtime int64
	var isPaused int
	var iid, libType, title, tagline, actorsJSON, studio, rating string
	if err := row.Scan(&sid, &itemID, &pos, &runtime, &isPaused, &iid, &libType, &title, &tagline, &actorsJSON, &studio, &rating); err == nil {
		return map[string]any{
			"id": iid, "library_type": libType, "title": title, "tagline": tagline, "actors_json": actorsJSON,
			"studio": studio, "official_rating": rating, "position_ticks": pos, "runtime_ticks": runtime,
		}
	}
	typ := "movies"
	if v, ok := c.Assignments[screen]; ok {
		typ = v
	}
	var items []map[string]any
	rows, _ := metadataDB.Query("SELECT id,library_type,title,tagline,actors_json,studio,official_rating,runtime_ticks FROM movies WHERE library_type=? ORDER BY title", typ)
	defer rows.Close()
	for rows.Next() {
		var id, libType, title, tagline, actors, studio, rating string
		var runtime int64
		rows.Scan(&id, &libType, &title, &tagline, &actors, &studio, &rating, &runtime)
		items = append(items, map[string]any{"id": id, "library_type": libType, "title": title, "tagline": tagline, "actors_json": actors, "studio": studio, "official_rating": rating, "runtime_ticks": runtime})
	}
	if len(items) == 0 {
		return nil
	}
	idx := 0
	sum := 0
	for _, ch := range screen {
		sum += int(ch)
	}
	idx = (sum) % len(items) // simpler; old uses charCodeAt reduce abs
	if idx < 0 {
		idx = -idx
	}
	if idx >= len(items) {
		idx = idx % len(items)
	}
	return items[idx]
}

func librariesWith(c Config) map[string]any {
	if c.JellyfinURL == "" || c.APIKey == "" || c.UserID == "" {
		return map[string]any{"libraries": []any{}}
	}
	b, err := httpGetWith(c, fmt.Sprintf("/Users/%s/Views", c.UserID))
	if err != nil {
		return map[string]any{"libraries": []any{}, "error": err.Error()}
	}
	var data struct {
		Items []map[string]any `json:"Items"`
	}
	json.Unmarshal(b, &data)
	libs := []map[string]string{}
	for _, x := range data.Items {
		if ct, _ := x["CollectionType"].(string); strings.EqualFold(ct, "movies") {
			id, _ := x["Id"].(string)
			name, _ := x["Name"].(string)
			libs = append(libs, map[string]string{"id": id, "name": name})
		}
	}
	return map[string]any{"libraries": libs}
}

func testJellyfin(c Config) error {
	if c.JellyfinURL == "" || c.APIKey == "" || c.UserID == "" {
		return fmt.Errorf("Jellyfin URL, API key, and user ID are required")
	}
	u := strings.TrimRight(c.JellyfinURL, "/") + "/Users/" + c.UserID
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header = http.Header{}
	authHeader := fmt.Sprintf("MediaBrowser Client=ScreenStage 2, Device=Kiosk Manager, DeviceId=screenstage-2, Version=1.0.0, Token=%s", c.APIKey)
	req.Header.Set("Authorization", authHeader)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("Jellyfin returned HTTP %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func lastSyncTime() time.Time {
	row := metadataDB.QueryRow("SELECT completed_at FROM sync_log ORDER BY id DESC LIMIT 1")
	var completed int64
	if err := row.Scan(&completed); err == nil && completed > 0 {
		return time.UnixMilli(completed)
	}
	return time.Time{}
}

func status() map[string]any {
	var last any
	row := metadataDB.QueryRow("SELECT id,started_at,completed_at,items_synced,posters_downloaded,status,error FROM sync_log ORDER BY id DESC LIMIT 1")
	var id int
	var started, completed int64
	var items, posters int
	var st, er string
	var erPtr *string
	_ = erPtr
	if err := row.Scan(&id, &started, &completed, &items, &posters, &st, &er); err == nil {
		last = map[string]any{"id": id, "started_at": started, "completed_at": completed, "items_synced": items, "posters_downloaded": posters, "status": st, "error": er}
	}
	var count int
	metadataDB.QueryRow("SELECT COUNT(*) FROM movies").Scan(&count)
	syncMu.Lock()
	prog := map[string]any{"running": syncRunning, "percent": syncPercent, "message": syncMessage}
	syncMu.Unlock()
	return map[string]any{"lastSync": last, "items": count, "syncProgress": prog}
}

func escapeHTML(s string) string {
	return html.EscapeString(s)
}

func formatTicks(t int64) string {
	d := time.Duration(t/10000) * time.Millisecond
	h := d / time.Hour
	d -= h * time.Hour
	m := d / time.Minute
	d -= m * time.Minute
	s := d / time.Second
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func browserBinary() string {
	if v := os.Getenv("KIOSK_BROWSER"); v != "" {
		if p, err := exec.LookPath(v); err == nil {
			return p
		}
	}
	for _, candidate := range []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(candidate); err == nil {
			return p
		}
	}
	for _, candidate := range []string{"/usr/bin/google-chrome-stable", "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func findXAuthority() string {
	for _, candidate := range []string{os.Getenv("KIOSK_XAUTHORITY"), os.Getenv("XAUTHORITY")} {
		if candidate != "" {
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
	}
	patterns := []string{
		"/run/user/*/gdm/Xauthority",
		"/run/user/*/.Xauthority",
		"/run/user/*/*auth*",
		"/run/user/*/xauth_*",
		"/var/run/lightdm/root/:0",
		"/home/*/.Xauthority",
		"/root/.Xauthority",
	}
	for _, pat := range patterns {
		if candidates, _ := filepath.Glob(pat); len(candidates) > 0 {
			for _, c := range candidates {
				if _, err := os.Stat(c); err == nil {
					return c
				}
			}
		}
	}
	return ""
}

func displayGeometry(screen string) (int, int, int, int) {
	out, err := exec.Command("xrandr", "--query").Output()
	if err != nil {
		return 0, 0, 1920, 1080
	}
	re := regexp.MustCompile(`(?m)` + regexp.QuoteMeta(screen) + ` connected (?:primary )?(\d+)x(\d+)\+(\d+)\+(\d+)`)
	m := re.FindStringSubmatch(string(out))
	if len(m) == 5 {
		w, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		x, _ := strconv.Atoi(m[3])
		y, _ := strconv.Atoi(m[4])
		if w > 0 && h > 0 {
			return x, y, w, h
		}
	}
	return 0, 0, 1920, 1080
}

func desktopUser() string {
	if v := getEnv("KIOSK_USER", ""); v != "" {
		return v
	}
	// try logged-in users
	out, _ := exec.Command("who").Output()
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] != "root" {
			return fields[0]
		}
	}
	// try Xorg owner
	out, _ = exec.Command("sh", "-c", "ps -o user= -C Xorg 2>/dev/null | head -1").Output()
	u := strings.TrimSpace(string(out))
	if u != "" && u != "root" {
		return u
	}
	// try any home directory user
	if entries, err := os.ReadDir("/home"); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				return e.Name()
			}
		}
	}
	return "kiosk"
}


func connectedScreens() map[string]bool {
	out, err := exec.Command("xrandr", "--query").Output()
	if err != nil {
		return nil
	}
	m := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == "connected" {
			m[fields[0]] = true
		}
	}
	return m
}

func displayRunning(screen string) bool {
	for _, p := range listProcPids() {
		// skip zombies
		stat, err := os.ReadFile(filepath.Join("/proc", p, "stat"))
		if err == nil {
			fields := strings.Fields(string(stat))
			if len(fields) > 2 && fields[2] == "Z" {
				continue
			}
		}
		c := readCmdline(p)
		if strings.Contains(c, "screenstage-display") && strings.Contains(c, "--screen="+screen) {
			return true
		}
	}
	return false
}

func listProcPids() []string {
	var out []string
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if e.IsDir() {
			name := e.Name()
			if len(name) > 0 && name[0] >= '0' && name[0] <= '9' {
				out = append(out, name)
			}
		}
	}
	return out
}

func readCmdline(pid string) string {
	data, err := os.ReadFile(filepath.Join("/proc", pid, "cmdline"))
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(string(data), "\x00", " ")
}


func spawnDisplays() {
	c := config()
	log.Printf("spawnDisplays: assignments=%v", c.Assignments)
	for screen := range c.Assignments {
		if displayRunning(screen) {
			log.Printf("spawnDisplays: %s already running, skipping", screen)
			continue
		}
		if cs := connectedScreens(); cs != nil && !cs[screen] {
			log.Printf("spawnDisplays: %s not connected, skipping", screen)
			continue
		}
		if _, err := os.Stat(filepath.Join(dataDir, "display-closed-"+screen)); err == nil {
			log.Printf("spawnDisplays: %s is marked closed, skipping", screen)
			continue
		}
		spawnDisplay(screen, c)
	}
}

func spawnDisplaysForce() {
	c := config()
	log.Printf("spawnDisplaysForce: assignments=%v", c.Assignments)
	for screen := range c.Assignments {
		if displayRunning(screen) {
			log.Printf("spawnDisplaysForce: %s already running, skipping", screen)
			continue
		}
		if cs := connectedScreens(); cs != nil && !cs[screen] {
			log.Printf("spawnDisplaysForce: %s not connected, skipping", screen)
			continue
		}
		os.Remove(filepath.Join(dataDir, "display-closed-"+screen))
		spawnDisplay(screen, c)
	}
}

func spawnDisplay(screen string, c Config) {
	x, y, w, h := displayGeometry(screen)
		pluginDir := os.Getenv("KIOSK_PLUGIN_ROOT")
		if pluginDir == "" {
			pluginDir = filepath.Dir(os.Args[0])
		}
		displayBin := filepath.Join(pluginDir, "screenstage-display")
		if _, err := os.Stat(displayBin); err != nil {
			displayBin = "screenstage-display"
		}
		libType := "movies"
		if c.Assignments != nil {
			if v, ok := c.Assignments[screen]; ok && v != "" {
				libType = v
			}
		}
		identity := getSetting("playbackIdentityMode", "none")
		rotation := "normal"
		if v := getSetting("rotations", ""); v != "" {
			var rotations map[string]string
			if err := json.Unmarshal([]byte(v), &rotations); err == nil {
				if r, ok := rotations[screen]; ok && r != "" {
					rotation = r
				}
			}
		}
		args := []string{
			"--config-dir=" + dataDir,
			"--screen=" + screen,
			"--library=" + libType,
			"--identity=" + identity,
			"--x=" + strconv.Itoa(x),
			"--y=" + strconv.Itoa(y),
			"--width=" + strconv.Itoa(w),
			"--height=" + strconv.Itoa(h),
			"--rotation=" + rotation,
			"--plugin-port=" + strconv.Itoa(port),
		}
		display := getEnv("DISPLAY", ":0")
		auth := findXAuthority()
		var cmd *exec.Cmd
		cmd = exec.Command(displayBin, args...)
		cmd.Env = append(os.Environ(), "DISPLAY="+display, "HOME=/tmp", "XDG_CACHE_HOME=/tmp", "XDG_CONFIG_HOME=/tmp")
		if auth != "" {
			cmd.Env = append(cmd.Env, "XAUTHORITY="+auth)
		}
		if rd := getEnv("XDG_RUNTIME_DIR", ""); rd != "" {
			cmd.Env = append(cmd.Env, "XDG_RUNTIME_DIR="+rd)
		} else if candidates, _ := filepath.Glob("/run/user/*"); len(candidates) > 0 {
			cmd.Env = append(cmd.Env, "XDG_RUNTIME_DIR="+candidates[0])
		}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			log.Println("spawn display failed:", err)
		} else {
			log.Println("spawned display for", screen)
			// Use xdotool to position window since Wails WindowSetPosition is unreliable
			go func(s string, px, py int) {
				log.Printf("goroutine started: s=%s px=%d py=%d", s, px, py)
				time.Sleep(5 * time.Second)
				xdotool := exec.Command("/usr/bin/xdotool", "search", "--name", "ScreenStage 2 - "+s)
				xdotool.Env = append(os.Environ(), "DISPLAY="+display, "XAUTHORITY="+auth)
				out, err := xdotool.Output()
				if err != nil {
					log.Printf("xdotool search error: %v", err)
					return
				}
				for _, line := range strings.Split(string(out), "\n") {
					line = strings.TrimSpace(line)
					if line == "" {
						continue
					}
					moveCmd := exec.Command("/usr/bin/xdotool", "windowmove", line, strconv.Itoa(px), strconv.Itoa(py))
					moveCmd.Env = append(os.Environ(), "DISPLAY="+display, "XAUTHORITY="+auth)
					if err := moveCmd.Run(); err != nil {
						log.Printf("xdotool move failed: %v", err)
					} else {
						log.Printf("xdotool moved %s to %d,%d", line, px, py)
					}
				}
			}(screen, x, y)
		}
}

func getEnv(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

// HTTP handler

func newHandler(plugin *screenstagePlugin, ctx sdk.Context) http.Handler {
	mux := http.NewServeMux()
	// API endpoints at /api/*
	apiMux := http.NewServeMux()
	saveSettingsHandler := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		for k, v := range body {
			if contains([]string{"jellyfinUrl", "apiKey", "userId", "movieLibrary", "threeDLibrary", "syncInterval", "assignments", "playbackUsers", "playbackDevices", "uiShowIcons", "uiTextMode", "uiShowTagline", "uiShowPlot", "uiShowBoth", "uiTaglineMode", "uiTaglineDuration", "uiShowActorNames", "uiShowActorBubbles", "uiType2d3dMode", "uiType2d3dSwapTime", "uiTrimYear", "uiShowYear", "uiShowBackground", "uiBgBlur", "uiPosterShadow", "uiPosterDuration", "syncEnabled", "syncAvoidDuplicates", "syncShowSeries", "syncShowRelated", "uiScreenMargin", "uiElementPadding", "uiGlobalScale", "uiAutoFit", "uiPosterScale", "uiTitleScale", "uiTaglineScale", "uiActorsScale", "uiBubblesScale", "uiBadgesScale", "uiStarsScale", "mediaServer", "uiPosterTexture", "uiBackgroundTexture", "uiPosterTextureStrength", "uiBackgroundTextureStrength", "uiPosterDim", "uiBackgroundDim", "uiColorCodedAreas"}, k) {
				if vv, ok := v.(map[string]any); ok {
					b, _ := json.Marshal(vv)
					setSetting(k, string(b))
				} else if vv, ok := v.([]any); ok {
					b, _ := json.Marshal(vv)
					setSetting(k, string(b))
				} else if vv, ok := v.(string); ok {
					setSetting(k, vv)
				} else {
					setSetting(k, fmt.Sprintf("%v", v))
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"success": true, "message": "Settings saved", "settings": config()})
	}
	apiMux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(config())
			return
		}
		if r.Method == http.MethodPost {
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			for k, v := range body {
				if contains([]string{"jellyfinUrl", "apiKey", "userId", "movieLibrary", "threeDLibrary", "syncInterval", "assignments", "playbackUsers", "playbackDevices", "uiShowIcons", "uiTextMode", "uiShowTagline", "uiShowPlot", "uiShowBoth", "uiTaglineMode", "uiTaglineDuration", "uiShowActorNames", "uiShowActorBubbles", "uiType2d3dMode", "uiType2d3dSwapTime", "uiTrimYear", "uiShowYear", "uiShowBackground", "uiBgBlur", "uiPosterShadow", "uiPosterDuration", "syncEnabled", "syncAvoidDuplicates", "syncShowSeries", "syncShowRelated", "uiScreenMargin", "uiElementPadding", "uiGlobalScale", "uiAutoFit", "uiPosterScale", "uiTitleScale", "uiTaglineScale", "uiActorsScale", "uiBubblesScale", "uiBadgesScale", "uiStarsScale", "mediaServer", "uiPosterTexture", "uiBackgroundTexture", "uiPosterTextureStrength", "uiBackgroundTextureStrength", "uiPosterDim", "uiBackgroundDim", "uiColorCodedAreas"}, k) {
					if vv, ok := v.(map[string]any); ok {
						b, _ := json.Marshal(vv)
						setSetting(k, string(b))
					} else if vv, ok := v.([]any); ok {
						b, _ := json.Marshal(vv)
						setSetting(k, string(b))
					} else if vv, ok := v.(string); ok {
						setSetting(k, vv)
					} else {
						setSetting(k, fmt.Sprintf("%v", v))
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"success": true, "message": "Settings saved", "settings": config()})
			return
		}
		http.NotFound(w, r)
	})
	apiMux.HandleFunc("/api/libraries", func(w http.ResponseWriter, r *http.Request) {
		c := config()
		var body map[string]any
		if r.Body != nil {
			json.NewDecoder(r.Body).Decode(&body)
		}
		if v, ok := body["jellyfinUrl"].(string); ok && v != "" {
			c.JellyfinURL = normalizeJellyfinURL(v)
		}
		if v, ok := body["apiKey"].(string); ok {
			c.APIKey = v
		}
		if v, ok := body["userId"].(string); ok && v != "" {
			c.UserID = v
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(librariesWith(c))
	})
	apiMux.HandleFunc("/api/sync", func(w http.ResponseWriter, r *http.Request) {
		go func() {
			if err := syncData(); err != nil {
				log.Println("sync error:", err)
			}
			sessions()
		}()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]bool{"started": true})
	})
	apiMux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(status())
	})
	apiMux.HandleFunc("/api/spawn-displays", func(w http.ResponseWriter, r *http.Request) {
		go spawnDisplaysForce()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]bool{"started": true})
	})
	apiMux.HandleFunc("/api/test", func(w http.ResponseWriter, r *http.Request) {
		c := config()
		var body map[string]any
		if r.Body != nil {
			json.NewDecoder(r.Body).Decode(&body)
		}
		if v, ok := body["jellyfinUrl"].(string); ok && v != "" {
			c.JellyfinURL = normalizeJellyfinURL(v)
		}
		if v, ok := body["apiKey"].(string); ok {
			c.APIKey = v
		}
		if v, ok := body["userId"].(string); ok {
			c.UserID = v
		}
		err := testJellyfin(c)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"success": false, "message": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "message": "Connected to Jellyfin successfully"})
	})
	apiMux.HandleFunc("/api/display-pick", func(w http.ResponseWriter, r *http.Request) {
		screen := r.URL.Query().Get("screen")
		library := r.URL.Query().Get("library")
		if library == "" { library = "movies" }
		if screen == "" { screen = "default" }
		id := pickDisplayMovie(screen, library)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": id})
	})
	apiMux.HandleFunc("/api/save-settings", saveSettingsHandler)
	mux.Handle("/api/", apiMux)
	mux.HandleFunc("/display", func(w http.ResponseWriter, r *http.Request) {
		screen := r.URL.Query().Get("screen")
		if screen == "" {
			screen = "default"
		}
		item := displayItem(screen)
		if item == nil {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<body style=\"background:#000;color:#fff\"><h1>Configure ScreenStage 2</h1></body>")
			return
		}
		progress := 0
		if rt, _ := item["runtime_ticks"].(int64); rt > 0 {
			pos, _ := item["position_ticks"].(int64)
			progress = int(pos * 100 / rt)
			if progress > 100 {
				progress = 100
			}
		}
		actors := []string{}
		if s, _ := item["actors_json"].(string); s != "" {
			json.Unmarshal([]byte(s), &actors)
		}
		libType := "movies"
		if v, _ := item["library_type"].(string); v != "" {
			libType = v
		}
		posterURL := fmt.Sprintf("/posters/%s/%s.jpg", libType, item["id"])
		title := html.EscapeString(fmt.Sprint(item["title"]))
		tagline := html.EscapeString(fmt.Sprint(item["tagline"]))
		studio := html.EscapeString(fmt.Sprint(item["studio"]))
		rating := html.EscapeString(fmt.Sprint(item["official_rating"]))
		actorsStr := html.EscapeString(strings.Join(actors, ", "))
		posStr := formatTicks(toInt64(item["position_ticks"]))
		runtimeStr := formatTicks(toInt64(item["runtime_ticks"]))
		htmlDoc := fmt.Sprintf(`<!doctype html><html><head><meta name="viewport" content="width=device-width"><style>html,body{margin:0;height:100%%;background:#050505;color:#fff;font-family:system-ui}main{height:100%%;display:grid;grid-template-rows:42%% 58%%;overflow:hidden}.poster{background:url('%s') center/contain no-repeat}.info{padding:2vh 4vw;background:#111}h1{font-size:clamp(20px,4vw,70px);margin:.1em 0}p{font-size:clamp(13px,1.8vw,28px);margin:.4em 0;color:#ddd}.bar{height:12px;background:#444;border-radius:8px}.fill{height:100%%;width:%d%%;background:#39d98a;border-radius:8px}.meta{display:flex;gap:2vw;flex-wrap:wrap}</style></head><body><main><div class="poster"></div><section class="info"><h1>%s</h1><p>%s</p><div class="meta"><p>Actors: %s</p><p>Studio: %s</p><p>Rating: %s</p></div><div class="bar"><div class="fill"></div></div><p>%s &nbsp;&nbsp; %s</p></section></main></body></html>`,
			posterURL, progress, title, tagline, actorsStr, studio, rating, posStr, runtimeStr)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, htmlDoc)
	})
	mux.Handle("/posters/", http.StripPrefix("/posters/", http.FileServer(http.Dir(filepath.Join(dataDir, "posters")))))
	mux.HandleFunc("/settings", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(".", "public", "settings.html"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		// support proxied requests: strip everything before /api/ or /display
		if idx := strings.Index(p, "/api/"); idx >= 0 {
			r2 := r.Clone(r.Context())
			r2.URL.Path = p[idx:]
			apiMux.ServeHTTP(w, r2)
			return
		}
		if idx := strings.Index(p, "/display"); idx >= 0 && strings.Contains(p, "display") {
			// only treat as display if path segment
			r2 := r.Clone(r.Context())
			r2.URL.Path = p[idx:]
			// call display handler via mux by re-dispatch? Use direct
			// We'll handle by setting path and calling a stored handler; instead invoke below.
			_ = r2
		}
		if strings.HasSuffix(p, "/settings") {
			http.ServeFile(w, r, filepath.Join(".", "public", "settings.html"))
			return
		}
		http.NotFound(w, r)
	})
	return mux
}

func toInt64(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case float64:
		return int64(t)
	case int:
		return int64(t)
	}
	return 0
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func sortStrings(s []string) { sort.Strings(s) }
