package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	moduleID     = "zakoai_proxy"
	defaultPort  = 1990
	upstreamAPI  = "https://api.github.com/repos/mizaawa/ZakoProxyCLI/releases/latest"
	upstreamRepo = "mizaawa/ZakoProxyCLI"
)

var (
	modDir          string
	dataDir         string
	cfgPath         string
	runtimePath     string
	logPath         string
	updateCachePath string
	logMu           sync.Mutex
	// Set at release time with -ldflags "-X main.defaultUpdateManifest=...".
	defaultUpdateManifest string
)

func initPaths() {
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		modDir = filepath.Dir(filepath.Dir(exe))
	}
	if v := os.Getenv("ZAKO_MODDIR"); v != "" {
		modDir = v
	}
	dataDir = "/data/adb/zakoai_proxy"
	if v := os.Getenv("ZAKO_DATA_DIR"); v != "" {
		dataDir = v
	}
	cfgPath = filepath.Join(dataDir, "config.env")
	runtimePath = filepath.Join(dataDir, "runtime.json")
	logPath = filepath.Join(dataDir, "logs", "zako.log")
	updateCachePath = filepath.Join(dataDir, "update-cache.json")
}

func proxyPath() string  { return filepath.Join(modDir, "bin", "zakoai-proxy") }
func ctlPath() string    { return filepath.Join(modDir, "bin", "zako-ctl") }
func consoleDir() string { return filepath.Join(modDir, "console") }

func ensureDirs() {
	for _, dir := range []string{
		dataDir,
		filepath.Join(dataDir, "logs"),
		filepath.Join(dataDir, "zako-data"),
		filepath.Join(dataDir, "update"),
		filepath.Join(dataDir, "backups"),
	} {
		_ = os.MkdirAll(dir, 0o755)
	}
}

func atomicWrite(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func emit(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func emitError(message string) {
	emit(map[string]any{"ok": false, "error": message})
}

type Config struct {
	Port           int    `json:"port"`
	PortFixed      bool   `json:"port_fixed"`
	BindHost       string `json:"bind_host"`
	Autostart      bool   `json:"autostart"`
	AutoUpdate     bool   `json:"auto_update"`
	DNSServers     string `json:"dns_servers"`
	UpdateManifest string `json:"update_manifest"`
}

func defaultConfig() Config {
	return Config{
		Port:           defaultPort,
		PortFixed:      false,
		BindHost:       "127.0.0.1",
		Autostart:      true,
		AutoUpdate:     true,
		UpdateManifest: defaultUpdateManifest,
	}
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}

func loadConfig() Config {
	cfg := defaultConfig()
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return cfg
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = unquote(val)
		switch key {
		case "PORT":
			if p, err := strconv.Atoi(val); err == nil && p >= 1 && p <= 65535 {
				cfg.Port = p
			}
		case "PORT_FIXED":
			cfg.PortFixed = val == "1" || strings.EqualFold(val, "true")
		case "BIND_HOST":
			if val == "127.0.0.1" || val == "0.0.0.0" {
				cfg.BindHost = val
			}
		case "AUTOSTART":
			cfg.Autostart = !(val == "0" || strings.EqualFold(val, "false"))
		case "AUTO_UPDATE":
			cfg.AutoUpdate = !(val == "0" || strings.EqualFold(val, "false"))
		case "DNS_SERVERS":
			cfg.DNSServers = val
		case "UPDATE_MANIFEST":
			cfg.UpdateManifest = val
		}
	}
	if strings.TrimSpace(cfg.UpdateManifest) == "" && strings.TrimSpace(defaultUpdateManifest) != "" {
		cfg.UpdateManifest = defaultUpdateManifest
	}
	return cfg
}

func writeConfig(cfg Config) error {
	b := fmt.Sprintf(`# ZakoAI Proxy KSU configuration (managed by WebUI)
PORT=%d
PORT_FIXED=%d
BIND_HOST=%s
AUTOSTART=%d
AUTO_UPDATE=%d
DNS_SERVERS=%s
UPDATE_MANIFEST=%s
`, cfg.Port, boolInt(cfg.PortFixed), cfg.BindHost, boolInt(cfg.Autostart), boolInt(cfg.AutoUpdate), cfg.DNSServers, cfg.UpdateManifest)
	return atomicWrite(cfgPath, []byte(b), 0o600)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func ensureConfigFile() {
	if _, err := os.Stat(cfgPath); err != nil {
		_ = writeConfig(defaultConfig())
	}
}

func logLine(component, format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	msg := fmt.Sprintf(format, args...)
	_, _ = fmt.Fprintf(f, "%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), component, msg)
}

type ModuleInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	VersionCode int    `json:"version_code"`
	Upstream    string `json:"upstream"`
}

func parseProps(text string) map[string]string {
	props := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			props[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return props
}

func moduleInfo() ModuleInfo {
	info := ModuleInfo{ID: moduleID, Name: "ZakoAI Proxy (KSU)", Version: "v0.0.0", VersionCode: 0}
	if b, err := os.ReadFile(filepath.Join(modDir, "module.prop")); err == nil {
		props := parseProps(string(b))
		if props["id"] != "" {
			info.ID = props["id"]
		}
		if props["name"] != "" {
			info.Name = props["name"]
		}
		if props["version"] != "" {
			info.Version = props["version"]
		}
		if n, err := strconv.Atoi(props["versionCode"]); err == nil {
			info.VersionCode = n
		}
	}
	if b, err := os.ReadFile(filepath.Join(modDir, "VERSION")); err == nil {
		info.Upstream = strings.TrimSpace(string(b))
	}
	if info.Upstream == "" {
		info.Upstream = "unknown"
	}
	return info
}

func versionParts(v string) []int {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, _ := strconv.Atoi(strings.TrimSpace(p))
		out[i] = n
	}
	return out
}

func versionCompare(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func validHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func lockControl() *os.File {
	f, err := os.OpenFile(filepath.Join(dataDir, "control.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	return f
}

func unlockControl(f *os.File) {
	if f != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
}

func main() {
	initPaths()
	ensureDirs()
	ensureConfigFile()

	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}

	switch cmd {
	case "supervise":
		os.Exit(supervise())

	case "start":
		lock := lockControl()
		defer unlockControl(lock)
		rt, err := startInternal(arg(1) == "--boot")
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error(), "runtime": rt})
			os.Exit(1)
		}
		emit(map[string]any{"ok": true, "runtime": rt})

	case "stop":
		lock := lockControl()
		defer unlockControl(lock)
		wasRunning, err := stopInternal()
		if err != nil {
			emitError(err.Error())
			os.Exit(1)
		}
		emit(map[string]any{"ok": true, "was_running": wasRunning, "message": "服务已停止"})

	case "restart":
		lock := lockControl()
		defer unlockControl(lock)
		rt, err := restartInternal()
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error(), "runtime": rt})
			os.Exit(1)
		}
		emit(map[string]any{"ok": true, "message": "服务已重启", "runtime": rt})

	case "status":
		emit(statusPayload())

	case "config":
		emit(map[string]any{"ok": true, "config": loadConfig(), "module": moduleInfo()})

	case "logs":
		n := 200
		if v, err := strconv.Atoi(arg(1)); err == nil {
			n = v
		}
		emit(logsPayload(n))

	case "clear-logs":
		emit(clearLogs())

	case "set-port":
		lock := lockControl()
		defer unlockControl(lock)
		p, err := strconv.Atoi(arg(1))
		if err != nil || p < 1 || p > 65535 {
			emitError("端口必须是 1-65535 之间的整数")
			os.Exit(1)
		}
		cfg := loadConfig()
		cfg.Port = p
		cfg.PortFixed = true
		if err := writeConfig(cfg); err != nil {
			emitError("保存配置失败: " + err.Error())
			os.Exit(1)
		}
		logLine("ctl", "自定义端口已保存: %d（固定端口）", p)
		rt, err := restartInternal()
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error(), "runtime": rt})
			os.Exit(1)
		}
		emit(map[string]any{"ok": true, "message": fmt.Sprintf("已切换到端口 %d", rt.Port), "runtime": rt})

	case "reset-port":
		lock := lockControl()
		defer unlockControl(lock)
		cfg := loadConfig()
		cfg.Port = defaultPort
		cfg.PortFixed = false
		if err := writeConfig(cfg); err != nil {
			emitError("保存配置失败: " + err.Error())
			os.Exit(1)
		}
		logLine("ctl", "端口已恢复默认 %d（占用时自动切换）", defaultPort)
		rt, err := restartInternal()
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error(), "runtime": rt})
			os.Exit(1)
		}
		emit(map[string]any{"ok": true, "message": fmt.Sprintf("已恢复默认端口，当前监听 %d", rt.Port), "runtime": rt})

	case "set-auto":
		lock := lockControl()
		defer unlockControl(lock)
		auto := arg(1) == "1"
		cfg := loadConfig()
		cfg.PortFixed = !auto
		if err := writeConfig(cfg); err != nil {
			emitError("保存配置失败: " + err.Error())
			os.Exit(1)
		}
		rt, err := restartInternal()
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error(), "runtime": rt})
			os.Exit(1)
		}
		msg := "已开启端口占用自动切换"
		if !auto {
			msg = "已关闭自动切换，固定使用配置端口"
		}
		emit(map[string]any{"ok": true, "message": msg, "runtime": rt})

	case "set-autostart":
		lock := lockControl()
		defer unlockControl(lock)
		on := arg(1) == "1"
		cfg := loadConfig()
		cfg.Autostart = on
		if err := writeConfig(cfg); err != nil {
			emitError("保存配置失败: " + err.Error())
			os.Exit(1)
		}
		emit(map[string]any{"ok": true, "autostart": on, "message": "开机自启设置已保存"})

	case "set-auto-update":
		lock := lockControl()
		defer unlockControl(lock)
		on := arg(1) == "1"
		cfg := loadConfig()
		cfg.AutoUpdate = on
		if err := writeConfig(cfg); err != nil {
			emitError("保存配置失败: " + err.Error())
			os.Exit(1)
		}
		message := "自动更新已关闭"
		if on {
			message = "自动更新已开启：每 6 小时检查一次上游源码版本"
		}
		emit(map[string]any{"ok": true, "auto_update": on, "message": message})

	case "set-bind":
		lock := lockControl()
		defer unlockControl(lock)
		host := arg(1)
		if host != "127.0.0.1" && host != "0.0.0.0" {
			emitError("监听地址只能是 127.0.0.1 或 0.0.0.0")
			os.Exit(1)
		}
		cfg := loadConfig()
		cfg.BindHost = host
		if err := writeConfig(cfg); err != nil {
			emitError("保存配置失败: " + err.Error())
			os.Exit(1)
		}
		rt, err := restartInternal()
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error(), "runtime": rt})
			os.Exit(1)
		}
		msg := "已关闭局域网共享"
		if host == "0.0.0.0" {
			msg = "已开启局域网共享"
		}
		emit(map[string]any{"ok": true, "message": msg, "runtime": rt})

	case "set-dns":
		lock := lockControl()
		defer unlockControl(lock)
		raw := arg(1)
		var normalized string
		if strings.TrimSpace(raw) != "" {
			ips := parseDNSList(raw)
			if len(ips) == 0 {
				emitError("DNS 格式无效，请填写 IP，多个用逗号分隔")
				os.Exit(1)
			}
			normalized = strings.Join(ips, ",")
		}
		cfg := loadConfig()
		cfg.DNSServers = normalized
		if err := writeConfig(cfg); err != nil {
			emitError("保存配置失败: " + err.Error())
			os.Exit(1)
		}
		ensureDNSConfig(cfg)
		rt, err := restartInternal()
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error(), "runtime": rt})
			os.Exit(1)
		}
		emit(map[string]any{"ok": true, "message": "DNS 设置已保存并重启", "runtime": rt})

	case "set-update-manifest":
		lock := lockControl()
		defer unlockControl(lock)
		raw := strings.TrimSpace(arg(1))
		if raw != "" && !validHTTPURL(raw) {
			emitError("更新源必须是 http(s) 链接")
			os.Exit(1)
		}
		cfg := loadConfig()
		cfg.UpdateManifest = raw
		if err := writeConfig(cfg); err != nil {
			emitError("保存配置失败: " + err.Error())
			os.Exit(1)
		}
		emit(map[string]any{"ok": true, "message": "模块更新源已保存"})

	case "check-update":
		emit(checkUpdate())

	case "autoupdate":
		lock := lockControl()
		defer unlockControl(lock)
		result, err := autoUpdateOnce()
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error(), "result": result})
			os.Exit(1)
		}
		emit(result)

	case "update-apply":
		lock := lockControl()
		defer unlockControl(lock)
		source := arg(1)
		if source == "" {
			source = "manifest"
		}
		result, err := updateApply(source)
		if err != nil {
			emit(map[string]any{"ok": false, "error": err.Error()})
			os.Exit(1)
		}
		emit(result)

	case "action":
		actionCommand()

	case "version":
		emit(map[string]any{"ok": true, "module": moduleInfo(), "config": loadConfig()})

	default:
		emitError("未知命令: " + cmd)
		os.Exit(1)
	}
}
