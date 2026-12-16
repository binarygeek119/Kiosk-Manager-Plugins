package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"system-info/sdk"
)

var (
	port  int
	token string
)

func init() {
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
		port = 9891
	}
	token = os.Getenv("KIOSK_PLUGIN_TOKEN")
}

func runCmd(name string, args ...string) string {
	cmd := exec.Command(name, args...)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func getCPUInfo() map[string]any {
	info := map[string]any{}
	// CPU model
	model := runCmd("sh", "-c", "grep -m1 'model name' /proc/cpuinfo | cut -d: -f2 | xargs")
	if model == "" {
		model = runCmd("uname", "-m")
	}
	info["model"] = model
	// Cores
	cores := runCmd("nproc")
	info["cores"] = cores
	// CPU usage from /proc/stat
	cpuUsage := getCPUUsage()
	info["usage_percent"] = cpuUsage
	// Load average
	loadavg := runCmd("cat", "/proc/loadavg")
	info["loadavg"] = loadavg
	return info
}

func getCPUUsage() float64 {
	readStat := func() (idle, total uint64) {
		data, err := os.ReadFile("/proc/stat")
		if err != nil {
			return
		}
		lines := strings.SplitN(string(data), "\n", 2)
		if len(lines) == 0 {
			return
		}
		fields := strings.Fields(lines[0])
		if len(fields) < 5 || fields[0] != "cpu" {
			return
		}
		for i := 1; i < len(fields); i++ {
			v, _ := strconv.ParseUint(fields[i], 10, 64)
			total += v
			if i == 4 {
				idle = v
			}
		}
		return
	}
	idle1, total1 := readStat()
	time.Sleep(1 * time.Second)
	idle2, total2 := readStat()
	if total2 <= total1 {
		return 0
	}
	idleDelta := idle2 - idle1
	totalDelta := total2 - total1
	if totalDelta == 0 {
		return 0
	}
	usage := (1 - float64(idleDelta)/float64(totalDelta)) * 100
	if usage < 0 {
		usage = 0
	}
	if usage > 100 {
		usage = 100
	}
	return usage
}

func getGPUInfo() []map[string]any {
	var gpus []map[string]any
	out := runCmd("lspci")
	for _, line := range strings.Split(out, "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "vga") || strings.Contains(lower, "3d") || strings.Contains(lower, "display") {
			gpus = append(gpus, map[string]any{
				"device": strings.TrimSpace(line),
			})
		}
	}
	if len(gpus) == 0 {
		gpus = append(gpus, map[string]any{"device": "No GPU detected"})
	}
	return gpus
}

func getRAMInfo() map[string]any {
	info := map[string]any{}
	out := runCmd("free", "-b")
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 && (fields[0] == "Mem:" || fields[0] == "Swap:") {
			total, _ := strconv.ParseUint(fields[1], 10, 64)
			used, _ := strconv.ParseUint(fields[2], 10, 64)
			free, _ := strconv.ParseUint(fields[3], 10, 64)
			key := strings.ToLower(strings.TrimSuffix(fields[0], ":"))
			info[key] = map[string]any{
				"total_bytes": total,
				"used_bytes":  used,
				"free_bytes":  free,
				"total_gb":    fmt.Sprintf("%.2f", float64(total)/1024/1024/1024),
				"used_gb":     fmt.Sprintf("%.2f", float64(used)/1024/1024/1024),
				"used_percent": func() float64 {
					if total == 0 {
						return 0
					}
					return float64(used) / float64(total) * 100
				}(),
			}
		}
	}
	return info
}

func getStorageInfo() []map[string]any {
	var disks []map[string]any
	out := runCmd("df", "-B1", "--output=source,size,used,avail,pcent,target")
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		if fields[0] == "source" || strings.HasPrefix(fields[0], "Filesystem") {
			continue
		}
		if strings.HasPrefix(fields[0], "tmpfs") || strings.HasPrefix(fields[0], "devtmpfs") || strings.HasPrefix(fields[0], "overlay") || strings.HasPrefix(fields[0], "efivarfs") || strings.HasPrefix(fields[0], "udev") {
			continue
		}
		size, _ := strconv.ParseUint(fields[1], 10, 64)
		used, _ := strconv.ParseUint(fields[2], 10, 64)
		avail, _ := strconv.ParseUint(fields[3], 10, 64)
		disks = append(disks, map[string]any{
			"device":      fields[0],
			"mount":       fields[5],
			"size_bytes":  size,
			"used_bytes":  used,
			"avail_bytes": avail,
			"size_gb":     fmt.Sprintf("%.2f", float64(size)/1024/1024/1024),
			"used_gb":     fmt.Sprintf("%.2f", float64(used)/1024/1024/1024),
			"avail_gb":    fmt.Sprintf("%.2f", float64(avail)/1024/1024/1024),
			"used_percent": strings.TrimSuffix(fields[4], "%"),
		})
	}
	if len(disks) == 0 {
		disks = append(disks, map[string]any{"device": "No storage info available"})
	}
	return disks
}

func getDockerInfo() map[string]any {
	info := map[string]any{}
	out := runCmd("docker", "info", "--format", "{{json .}}")
	if out != "" {
		var docker map[string]any
		if json.Unmarshal([]byte(out), &docker) == nil {
			info = docker
		}
	} else {
		info["error"] = "Docker not available or no permission"
	}
	// container count
	containers := runCmd("docker", "ps", "-q")
	if containers != "" {
		lines := strings.Split(containers, "\n")
		info["running_containers"] = len(lines)
	} else {
		info["running_containers"] = 0
	}
	// image count
	images := runCmd("docker", "images", "-q")
	if images != "" {
		info["images"] = len(strings.Split(images, "\n"))
	} else {
		info["images"] = 0
	}
	return info
}

func getUpdateCount() map[string]any {
	info := map[string]any{}
	// apt updates
	aptOut := runCmd("sh", "-c", "apt list --upgradable 2>/dev/null | grep -v 'Listing' | wc -l")
	aptCount, _ := strconv.Atoi(strings.TrimSpace(aptOut))
	info["apt_updates"] = aptCount
	// docker images needing updates (check if any)
	info["docker_updates"] = 0
	// system update count (combine)
	info["total"] = aptCount
	return info
}

func getSystemInfo() map[string]any {
	hostname, _ := os.Hostname()
	return map[string]any{
		"hostname": hostname,
		"os":       runtime.GOOS,
		"arch":     runtime.GOARCH,
		"uptime":   runCmd("uptime", "-p"),
		"kernel":   runCmd("uname", "-r"),
		"cpu":      getCPUInfo(),
		"gpu":      getGPUInfo(),
		"ram":      getRAMInfo(),
		"storage":  getStorageInfo(),
		"docker":   getDockerInfo(),
		"updates":  getUpdateCount(),
	}
}

func main() {
	pluginDir := os.Getenv("KIOSK_PLUGIN_ROOT")
	if pluginDir == "" {
		pluginDir = "."
	}
	manifestBytes, _ := os.ReadFile(filepath.Join(pluginDir, "manifest.json"))
	var manifest sdk.Manifest
	json.Unmarshal(manifestBytes, &manifest)

	d := sdk.Open()
	if d != nil {
		d.Get("init")
	}

	ctx := sdk.Context{Name: "system-info", DataDirectory: sdk.ConfigDirectory(), ConfigDirectory: sdk.ConfigDirectory(), Manifest: &manifest}
	plugin := &systemInfoPlugin{}
	plugin.OnLoad(ctx)

	// cache for system info
	var cachedInfo map[string]any
	var cachedAt time.Time
	var cacheMu sync.Mutex

	server := sdk.Handshake(&manifest, port, token)
	server.Handle("api/info", "GET", func(r *http.Request, body any) (any, error) {
		cacheMu.Lock()
		defer cacheMu.Unlock()
		// Force refresh if requested
		forceRefresh := r.URL.Query().Get("refresh") == "1"
		// Return cached if less than 30 seconds old and not forced
		if !forceRefresh && cachedInfo != nil && time.Since(cachedAt) < 30*time.Second {
			cachedInfo["last_updated"] = cachedAt.Format(time.RFC3339)
			cachedInfo["cached"] = true
			return cachedInfo, nil
		}
		info := getSystemInfo()
		info["last_updated"] = time.Now().Format(time.RFC3339)
		info["cached"] = false
		cachedInfo = info
		cachedAt = time.Now()
		return info, nil
	})

	select {}
}

type systemInfoPlugin struct{}

func (p *systemInfoPlugin) OnLoad(ctx sdk.Context) error {
	d := sdk.Open()
	if d != nil {
		d.Set("last_seen", time.Now().Format(time.RFC3339))
	}
	return nil
}
func (p *systemInfoPlugin) OnUnload() error { return nil }
func (p *systemInfoPlugin) Info() sdk.Info  { return sdk.Info{Status: "running"} }
func (p *systemInfoPlugin) API(op string, req sdk.Request) (any, error) {
	return map[string]any{"status": "running"}, nil
}

var _ = http.Server{}