package sdk

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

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

type Manifest struct {
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Author      string            `json:"author,omitempty"`
	Description string            `json:"description,omitempty"`
	Homepage    string            `json:"homepage,omitempty"`
	License     string            `json:"license,omitempty"`
	Port        int               `json:"port"`
	UI          *UI               `json:"ui,omitempty"`
	API         *API              `json:"api,omitempty"`
	Events      []Event           `json:"events,omitempty"`
	Settings    []Setting         `json:"settings,omitempty"`
	Caps        []string          `json:"caps,omitempty"`
	ReqKM       string            `json:"req_km,omitempty"`
	Commands    map[string]string `json:"cmds,omitempty"`
	Files       map[string]string `json:"files,omitempty"`
	Apps        []App             `json:"apps,omitempty"`
}

type App struct {
	Name     string            `json:"name"`
	Unit     string            `json:"unit"`
	Screen   int               `json:"screen"`
	Path     string            `json:"path"`
	Env      map[string]string `json:"env,omitempty"`
	WantedBy string            `json:"wantedby,omitempty"`
}

type UI struct {
	Page    string `json:"page"`
	Icon    string `json:"icon,omitempty"`
	Sidebar *bool  `json:"sidebar,omitempty"`
}

type API struct {
	Base   string  `json:"base,omitempty"`
	Routes []Route `json:"routes,omitempty"`
}

type Route struct {
	Op     string         `json:"op"`
	Method string         `json:"method,omitempty"`
	Desc   string         `json:"desc,omitempty"`
	Args   map[string]any `json:"args,omitempty"`
	Result map[string]any `json:"result,omitempty"`
}

type Event struct {
	Name    string         `json:"name"`
	Desc    string         `json:"desc,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`
}

type Setting struct {
	Key      string   `json:"key"`
	Type     string   `json:"type"`
	Label    string   `json:"label"`
	Default  any      `json:"default,omitempty"`
	Desc     string   `json:"desc,omitempty"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required,omitempty"`
}

type Context struct {
	Name            string
	Manifest        *Manifest
	DataDirectory   string
	ConfigDirectory string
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

type ErrorBody struct {
	Code   string `json:"code"`
	Msg    string `json:"msg"`
	Detail any    `json:"detail,omitempty"`
}

type ErrorEnvelope struct {
	OK    bool       `json:"ok"`
	Error *ErrorBody `json:"error,omitempty"`
}

func ValidateManifest(manifest *Manifest, currentVersion string, allowedCaps map[string]bool) error {
	if manifest == nil || manifest.Name == "" {
		return fmt.Errorf("manifest name is required")
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]+$`).MatchString(manifest.Name) {
		return fmt.Errorf("manifest name is invalid")
	}
	if !regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+([+-][0-9A-Za-z.-]+)?$`).MatchString(manifest.Version) {
		return fmt.Errorf("manifest version must be semver")
	}
	if manifest.Port <= 0 || manifest.Port > 65535 {
		return fmt.Errorf("manifest port is required and must be valid")
	}
	seen := map[string]bool{}
	if manifest.API != nil {
		for i := range manifest.API.Routes {
			route := &manifest.API.Routes[i]
			if route.Op == "" || seen[route.Op] {
				return fmt.Errorf("route operations must be unique and non-empty")
			}
			seen[route.Op] = true
			if route.Method == "" {
				route.Method = "POST"
			}
			route.Method = strings.ToUpper(route.Method)
			if route.Method != "GET" && route.Method != "POST" && route.Method != "PUT" && route.Method != "DELETE" {
				return fmt.Errorf("invalid method for route %s", route.Op)
			}
		}
	}
	for _, cap := range manifest.Caps {
		if !allowedCaps[cap] {
			return fmt.Errorf("capability is not allowed: %s", cap)
		}
	}
	if manifest.UI != nil && manifest.UI.Page == "" {
		return fmt.Errorf("ui.page is required when ui is defined")
	}
	for _, setting := range manifest.Settings {
		valid := map[string]bool{"string": true, "int": true, "float": true, "bool": true, "select": true, "multiselect": true}
		if setting.Key == "" || setting.Label == "" || !valid[setting.Type] {
			return fmt.Errorf("invalid setting %s", setting.Key)
		}
		if (setting.Type == "select" || setting.Type == "multiselect") && len(setting.Options) == 0 {
			return fmt.Errorf("setting %s requires options", setting.Key)
		}
	}
	for _, app := range manifest.Apps {
		if app.Name == "" || app.Unit == "" || app.Path == "" {
			return fmt.Errorf("app name, unit, and path are required")
		}
		if filepath.IsAbs(app.Path) || strings.HasPrefix(filepath.Clean(app.Path), "..") {
			return fmt.Errorf("app path must be relative: %s", app.Path)
		}
		if app.Screen < 0 {
			return fmt.Errorf("app screen must not be negative")
		}
	}
	if manifest.ReqKM != "" && currentVersion != "" && newerVersion(manifest.ReqKM, currentVersion) {
		return fmt.Errorf("plugin requires Kiosk Manager %s", manifest.ReqKM)
	}
	return nil
}

func newerVersion(required, current string) bool {
	parse := func(value string) [3]int {
		var result [3]int
		parts := strings.Split(strings.TrimPrefix(value, "v"), ".")
		for i := 0; i < len(parts) && i < 3; i++ {
			fmt.Sscan(parts[i], &result[i])
		}
		return result
	}
	a, b := parse(required), parse(current)
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func ManifestJSON(manifest *Manifest) ([]byte, error) { return json.MarshalIndent(manifest, "", "  ") }
