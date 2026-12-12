package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"example-system-info/sdk"
)

func main() {
	manifest := &sdk.Manifest{}
	manifestBytes, _ := os.ReadFile(filepath.Join(os.Getenv("KIOSK_PLUGIN_ROOT"), "manifest.json"))
	if len(manifestBytes) == 0 {
		manifestBytes, _ = os.ReadFile("manifest.json")
	}
	json.Unmarshal(manifestBytes, manifest)
	port := 9891
	if value := os.Getenv("KM_PLUGIN_PORT"); value != "" {
		port, _ = strconv.Atoi(value)
	} else if value := os.Getenv("PORT"); value != "" {
		port, _ = strconv.Atoi(value)
	}
	token := os.Getenv("KIOSK_PLUGIN_TOKEN")
	database := sdk.Open()
	server := sdk.Handshake(manifest, port, token)
	server.Handle("info", "GET", func(_ *http.Request, _ any) (any, error) {
		hostname, _ := os.Hostname()
		return map[string]any{"platform": runtime.GOOS, "hostname": hostname}, nil
	})
	_ = database
	select {}
}
