package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Runtime struct {
	State          string `json:"state"`
	PID            int    `json:"pid"`
	SupervisorPID  int    `json:"supervisor_pid"`
	Port           int    `json:"port"`
	ConfiguredPort int    `json:"configured_port"`
	PortFixed      bool   `json:"port_fixed"`
	Fallback       bool   `json:"fallback"`
	BindHost       string `json:"bind_host"`
	StartedAt      int64  `json:"started_at"`
	Version        string `json:"version"`
	Message        string `json:"message"`
}

func writeRuntime(rt Runtime) {
	b, err := json.MarshalIndent(rt, "", "  ")
	if err != nil {
		return
	}
	_ = atomicWrite(runtimePath, append(b, '\n'), 0o644)
}

func readRuntime() Runtime {
	var rt Runtime
	b, err := os.ReadFile(runtimePath)
	if err != nil {
		return rt
	}
	_ = json.Unmarshal(b, &rt)
	return rt
}

func procAlive(pid int, needle string) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	if needle != "" {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			return false
		}
		cmd := strings.ReplaceAll(string(b), "\x00", " ")
		if !strings.Contains(cmd, needle) {
			return false
		}
	}
	return true
}

func portAvailable(host string, port int) bool {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}

// choosePort respects a user-fixed port, while the default (auto) mode falls
// forward to the next free port when the configured one is already occupied.
func choosePort(cfg Config) (int, bool, error) {
	if cfg.PortFixed {
		if portAvailable(cfg.BindHost, cfg.Port) {
			return cfg.Port, false, nil
		}
		return 0, false, fmt.Errorf("自定义端口 %d 已被占用", cfg.Port)
	}
	for p := cfg.Port; p <= 65535; p++ {
		if portAvailable(cfg.BindHost, p) {
			return p, p != cfg.Port, nil
		}
	}
	return 0, false, fmt.Errorf("从 %d 开始没有可用端口", cfg.Port)
}

func healthCheck(port int) (bool, string) {
	if port <= 0 {
		return false, ""
	}
	client := &http.Client{
		Timeout: 1500 * time.Millisecond,
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
		},
	}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/health", port))
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, ""
	}
	var v struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&v); err != nil {
		return false, ""
	}
	return v.Status == "ok", v.Version
}

const maxLogBytes = 4 * 1024 * 1024

func rotateLogFile(path string, maxBytes int64) {
	if st, err := os.Stat(path); err == nil && st.Size() > maxBytes {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
}

func rotateLogIfNeeded() {
	rotateLogFile(logPath, maxLogBytes)
}

// rotatingLogWriter caps the proxy log while the proxy keeps running.
// Rotation used to happen only before a (re)start, so a proxy that stayed
// up for weeks could grow zako.log without bound.
type rotatingLogWriter struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

func newRotatingLogWriter(path string) (*rotatingLogWriter, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	w := &rotatingLogWriter{path: path, f: f}
	if st, err := f.Stat(); err == nil {
		w.size = st.Size()
	}
	return w, nil
}

func (w *rotatingLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.size > 0 && w.size+int64(len(p)) > maxLogBytes {
		_ = w.f.Close()
		_ = os.Remove(w.path + ".1")
		_ = os.Rename(w.path, w.path+".1")
		f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return 0, err
		}
		w.f = f
		w.size = 0
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingLogWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.f.Close()
}

func killChild(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !procAlive(pid, "zakoai-proxy") {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func supervise() int {
	ensureDirs()
	ensureConfigFile()
	lockFile, err := os.OpenFile(filepath.Join(dataDir, "supervisor.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return 1
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		// Another supervisor owns this data directory.
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	logLine("supervisor", "看护进程启动 pid=%d", os.Getpid())
	go autoUpdateScheduler(ctx)
	info := moduleInfo()

	for ctx.Err() == nil {
		cfg := loadConfig()
		ensureDNSConfig(cfg)
		port, fallback, err := choosePort(cfg)
		if err != nil {
			rt := Runtime{
				State: "error", SupervisorPID: os.Getpid(),
				ConfiguredPort: cfg.Port, PortFixed: cfg.PortFixed,
				BindHost: cfg.BindHost, Version: info.Upstream,
				Message: err.Error(),
			}
			writeRuntime(rt)
			logLine("supervisor", "%s；3 秒后重试", err.Error())
			if !sleepCtx(ctx, 3*time.Second) {
				break
			}
			continue
		}
		if fallback {
			logLine("supervisor", "端口 %d 被占用，自动切换到 %d", cfg.Port, port)
		}
		rotateLogIfNeeded()
		lf, err := newRotatingLogWriter(logPath)
		if err != nil {
			logLine("supervisor", "无法打开日志文件: %v", err)
			if !sleepCtx(ctx, 2*time.Second) {
				break
			}
			continue
		}
		envPath := filepath.Join(dataDir, ".env")
		if _, err := os.Stat(envPath); os.IsNotExist(err) {
			_ = os.WriteFile(envPath, []byte("# ZakoAI Proxy KSU settings\n"), 0o600)
		}
		child := exec.Command(proxyPath())
		child.Dir = dataDir
		child.Env = append(os.Environ(),
			"DATA_DIR="+filepath.Join(dataDir, "zako-data"),
			"WEB_DIR="+consoleDir(),
			"BIND_ADDR="+net.JoinHostPort(cfg.BindHost, strconv.Itoa(port)),
			"RUST_LOG=zakoai_proxy=info",
			"ZAKO_DNS_FILE="+dnsConfPath(),
			"NO_COLOR=1",
			"HOME="+dataDir,
		)
		child.Stdout = lf
		child.Stderr = lf
		child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		rt := Runtime{
			State: "starting", SupervisorPID: os.Getpid(), Port: port,
			ConfiguredPort: cfg.Port, PortFixed: cfg.PortFixed, Fallback: fallback,
			BindHost: cfg.BindHost, StartedAt: time.Now().Unix(), Version: info.Upstream,
		}
		if err := child.Start(); err != nil {
			_ = lf.Close()
			rt.State = "error"
			rt.Message = "启动代理失败: " + err.Error()
			writeRuntime(rt)
			logLine("supervisor", "%s", rt.Message)
			if !sleepCtx(ctx, 3*time.Second) {
				break
			}
			continue
		}
		pid := child.Process.Pid
		rt.PID = pid
		writeRuntime(rt)
		logLine("supervisor", "代理进程启动 pid=%d 端口=%d 监听=%s", pid, port, cfg.BindHost)

		waitCh := make(chan error, 1)
		go func() { waitCh <- child.Wait() }()
		healthy := false
		healthVersion := ""
		exited := false
		var exitErr error
		deadline := time.Now().Add(25 * time.Second)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			select {
			case exitErr = <-waitCh:
				exited = true
			default:
			}
			if exited {
				break
			}
			if ok, ver := healthCheck(port); ok {
				healthy = true
				healthVersion = ver
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		if ctx.Err() != nil {
			if !exited {
				killChild(pid)
				<-waitCh
			}
			_ = lf.Close()
			writeRuntime(Runtime{
				State: "stopped", SupervisorPID: os.Getpid(), ConfiguredPort: cfg.Port,
				PortFixed: cfg.PortFixed, BindHost: cfg.BindHost, Version: info.Upstream,
				Message: "服务已停止",
			})
			logLine("supervisor", "收到停止信号，代理已关闭")
			return 0
		}
		if !healthy {
			if !exited {
				killChild(pid)
				<-waitCh
			}
			rt.State = "error"
			rt.PID = 0
			if exited {
				rt.Message = "代理进程提前退出，未能通过健康检查"
				if exitErr != nil {
					rt.Message += ": " + exitErr.Error()
				}
			} else {
				rt.Message = "代理启动后健康检查超时"
			}
			writeRuntime(rt)
			logLine("supervisor", "端口 %d 启动失败（%s），终止并重试", port, rt.Message)
			_ = lf.Close()
			if !sleepCtx(ctx, 2*time.Second) {
				break
			}
			continue
		}
		rt.State = "running"
		rt.Message = "服务正常"
		if healthVersion != "" {
			rt.Version = healthVersion
		}
		writeRuntime(rt)
		logLine("supervisor", "服务就绪: http://127.0.0.1:%d/ 版本=%s", port, rt.Version)

		select {
		case <-ctx.Done():
			logLine("supervisor", "收到停止信号，正在关闭代理 pid=%d", pid)
			killChild(pid)
			<-waitCh
			_ = lf.Close()
			writeRuntime(Runtime{
				State: "stopped", SupervisorPID: os.Getpid(), ConfiguredPort: cfg.Port,
				PortFixed: cfg.PortFixed, BindHost: cfg.BindHost, Version: info.Upstream,
				Message: "服务已停止",
			})
			logLine("supervisor", "服务已停止")
			return 0
		case err := <-waitCh:
			_ = lf.Close()
			rt.State = "error"
			rt.PID = 0
			if err != nil {
				rt.Message = "代理进程异常退出: " + err.Error()
			} else {
				rt.Message = "代理进程已退出"
			}
			writeRuntime(rt)
			logLine("supervisor", "%s，2 秒后重启", rt.Message)
			if !sleepCtx(ctx, 2*time.Second) {
				break
			}
		}
	}

	cfg := loadConfig()
	writeRuntime(Runtime{
		State: "stopped", SupervisorPID: 0, ConfiguredPort: cfg.Port,
		PortFixed: cfg.PortFixed, BindHost: cfg.BindHost,
		Version: moduleInfo().Upstream, Message: "服务已停止",
	})
	logLine("supervisor", "看护进程退出")
	return 0
}

func startInternal(boot bool) (Runtime, error) {
	ensureDirs()
	ensureConfigFile()
	cfg := loadConfig()
	if boot && !cfg.Autostart {
		return Runtime{
			State: "disabled", ConfiguredPort: cfg.Port, PortFixed: cfg.PortFixed,
			BindHost: cfg.BindHost, Message: "开机自启已关闭",
		}, nil
	}
	ensureDNSConfig(cfg)

	rt := readRuntime()
	if procAlive(rt.SupervisorPID, "zako-ctl") {
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			rt = readRuntime()
			if !procAlive(rt.SupervisorPID, "zako-ctl") {
				break
			}
			if rt.State == "running" && procAlive(rt.PID, "zakoai-proxy") {
				if ok, _ := healthCheck(rt.Port); ok {
					return rt, nil
				}
			}
			if rt.State == "error" && rt.PID == 0 && rt.Message != "" {
				return rt, errors.New(rt.Message)
			}
			time.Sleep(200 * time.Millisecond)
		}
		if procAlive(rt.SupervisorPID, "zako-ctl") {
			if rt.State == "running" {
				return rt, nil
			}
			return rt, errors.New("服务正在启动，请稍后刷新")
		}
	}

	_ = os.Remove(runtimePath)
	exe := ctlPath()
	if _, err := os.Stat(exe); err != nil {
		exe, _ = os.Executable()
	}
	bootLogPath := filepath.Join(dataDir, "logs", "supervisor-boot.log")
	rotateLogFile(bootLogPath, 1024*1024)
	bootLog, err := os.OpenFile(bootLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return Runtime{}, fmt.Errorf("无法写入启动日志: %w", err)
	}
	cmd := exec.Command(exe, "supervise")
	cmd.Env = os.Environ()
	cmd.Stdout = bootLog
	cmd.Stderr = bootLog
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = bootLog.Close()
		return Runtime{}, fmt.Errorf("启动看护进程失败: %w", err)
	}
	newPid := cmd.Process.Pid
	_ = cmd.Process.Release()
	_ = bootLog.Close()

	deadline := time.Now().Add(30 * time.Second)
	missed := 0
	for time.Now().Before(deadline) {
		rt = readRuntime()
		if rt.SupervisorPID == newPid {
			if rt.State == "running" && procAlive(rt.PID, "zakoai-proxy") {
				if ok, _ := healthCheck(rt.Port); ok {
					return rt, nil
				}
			}
			if rt.State == "error" && rt.PID == 0 && rt.Message != "" {
				return rt, errors.New(rt.Message)
			}
		}
		// Right after fork/exec, /proc/<pid>/cmdline can be briefly empty.
		// Require the process to look gone for two seconds before failing.
		if procAlive(newPid, "zako-ctl") {
			missed = 0
		} else {
			missed++
			if missed >= 10 {
				if rt.State == "error" && rt.Message != "" {
					return rt, errors.New(rt.Message)
				}
				return rt, errors.New("看护进程已退出，请查看日志")
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return rt, errors.New("启动超时，请查看日志")
}

func stopInternal() (bool, error) {
	rt := readRuntime()
	sup := rt.SupervisorPID
	child := rt.PID
	wasRunning := procAlive(sup, "zako-ctl") || procAlive(child, "zakoai-proxy")
	if procAlive(sup, "zako-ctl") {
		_ = syscall.Kill(sup, syscall.SIGTERM)
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) && procAlive(sup, "zako-ctl") {
			time.Sleep(100 * time.Millisecond)
		}
		if procAlive(sup, "zako-ctl") {
			_ = syscall.Kill(sup, syscall.SIGKILL)
			time.Sleep(300 * time.Millisecond)
		}
	}
	rt = readRuntime()
	if rt.PID > 0 && procAlive(rt.PID, "zakoai-proxy") {
		killChild(rt.PID)
	}
	if child > 0 && procAlive(child, "zakoai-proxy") {
		killChild(child)
	}
	cfg := loadConfig()
	info := moduleInfo()
	writeRuntime(Runtime{
		State: "stopped", SupervisorPID: 0, ConfiguredPort: cfg.Port,
		PortFixed: cfg.PortFixed, BindHost: cfg.BindHost,
		Version: info.Upstream, Message: "服务已停止",
	})
	if wasRunning {
		logLine("ctl", "服务已停止")
	}
	return wasRunning, nil
}

func restartInternal() (Runtime, error) {
	if _, err := stopInternal(); err != nil {
		return Runtime{}, err
	}
	return startInternal(false)
}

type UpdateSummary struct {
	Available       bool   `json:"available"`
	ModuleAvailable bool   `json:"module_available"`
	ModuleLatest    string `json:"module_latest"`
	UpstreamLatest  string `json:"upstream_latest"`
	UpstreamNewer   bool   `json:"upstream_newer"`
	CheckedAt       int64  `json:"checked_at"`
}

func readUpdateSummary() UpdateSummary {
	var summary UpdateSummary
	b, err := os.ReadFile(updateCachePath)
	if err != nil {
		return summary
	}
	var res CheckResult
	if err := json.Unmarshal(b, &res); err != nil {
		return summary
	}
	summary.ModuleAvailable = res.Module.Available
	if res.Module.UpstreamVersion != "" {
		summary.ModuleLatest = res.Module.UpstreamVersion
	} else {
		summary.ModuleLatest = res.Module.Version
	}
	summary.UpstreamLatest = res.Upstream.Version
	summary.UpstreamNewer = res.Upstream.Newer
	summary.Available = res.Module.Available || res.Upstream.Newer
	summary.CheckedAt = res.CheckedAt
	return summary
}

type Status struct {
	OK                bool          `json:"ok"`
	Running           bool          `json:"running"`
	Healthy           bool          `json:"healthy"`
	State             string        `json:"state"`
	Port              int           `json:"port"`
	ConfiguredPort    int           `json:"configured_port"`
	PortFixed         bool          `json:"port_fixed"`
	AutoFallback      bool          `json:"auto_fallback"`
	Fallback          bool          `json:"fallback"`
	BindHost          string        `json:"bind_host"`
	LanEnabled        bool          `json:"lan_enabled"`
	LanIP             string        `json:"lan_ip"`
	LanURL            string        `json:"lan_url"`
	LocalURL          string        `json:"local_url"`
	ConsoleURL        string        `json:"console_url"`
	APIURL            string        `json:"api_url"`
	PID               int           `json:"pid"`
	SupervisorPID     int           `json:"supervisor_pid"`
	SupervisorAlive   bool          `json:"supervisor_alive"`
	Version           string        `json:"version"`
	UpstreamVersion   string        `json:"upstream_version"`
	ModuleVersion     string        `json:"module_version"`
	ModuleVersionCode int           `json:"module_version_code"`
	StartedAt         int64         `json:"started_at"`
	UptimeSeconds     int64         `json:"uptime_seconds"`
	Message           string        `json:"message"`
	LogPath           string        `json:"log_path"`
	DNS               string        `json:"dns"`
	UpdateManifest    string        `json:"update_manifest"`
	AutoUpdate        bool          `json:"auto_update"`
	Update            UpdateSummary `json:"update"`
}

func statusPayload() Status {
	cfg := loadConfig()
	info := moduleInfo()
	rt := readRuntime()
	supAlive := procAlive(rt.SupervisorPID, "zako-ctl")
	childAlive := procAlive(rt.PID, "zakoai-proxy")
	running := supAlive && childAlive && rt.State == "running"
	healthy := false
	version := info.Upstream
	if running {
		if ok, ver := healthCheck(rt.Port); ok {
			healthy = true
			if ver != "" {
				version = ver
			}
		}
	}
	port := rt.Port
	if port <= 0 {
		port = cfg.Port
	}
	state := "stopped"
	if running && healthy {
		state = "running"
	} else if running {
		state = "starting"
	} else if supAlive {
		state = rt.State
		if state == "" {
			state = "starting"
		}
	}
	message := rt.Message
	if running && !healthy {
		message = "健康检查失败，正在重启"
	}
	if !running && !supAlive && message == "" {
		message = "服务未运行"
	}
	lanIP := lanIP()
	lanEnabled := cfg.BindHost == "0.0.0.0"
	localURL := fmt.Sprintf("http://127.0.0.1:%d/", port)
	lanURL := ""
	if lanEnabled && lanIP != "" {
		lanURL = fmt.Sprintf("http://%s:%d/", lanIP, port)
	}
	var uptime int64
	if running && rt.StartedAt > 0 {
		uptime = time.Now().Unix() - rt.StartedAt
	}
	return Status{
		OK: true, Running: running, Healthy: healthy, State: state,
		Port: port, ConfiguredPort: cfg.Port, PortFixed: cfg.PortFixed,
		AutoFallback: !cfg.PortFixed, Fallback: rt.Fallback && running,
		BindHost: cfg.BindHost, LanEnabled: lanEnabled, LanIP: lanIP,
		LanURL: lanURL, LocalURL: localURL, ConsoleURL: localURL,
		APIURL: fmt.Sprintf("http://127.0.0.1:%d/v1", port),
		PID:    rt.PID, SupervisorPID: rt.SupervisorPID, SupervisorAlive: supAlive,
		Version: version, UpstreamVersion: info.Upstream,
		ModuleVersion: info.Version, ModuleVersionCode: info.VersionCode,
		StartedAt: rt.StartedAt, UptimeSeconds: uptime, Message: message,
		LogPath: logPath, DNS: strings.Join(currentDNSServers(), ", "),
		UpdateManifest: cfg.UpdateManifest, AutoUpdate: cfg.AutoUpdate,
		Update: readUpdateSummary(),
	}
}

func lanIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var candidates []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		name := strings.ToLower(iface.Name)
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			s := ip.To4().String()
			if strings.HasPrefix(name, "wlan") || strings.HasPrefix(name, "swlan") || strings.HasPrefix(name, "ap") {
				return s
			}
			candidates = append(candidates, s)
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return ""
}

func logsPayload(n int) map[string]any {
	if n <= 0 {
		n = 200
	}
	if n < 10 {
		n = 10
	}
	if n > 2000 {
		n = 2000
	}
	out := map[string]any{"ok": true, "path": logPath, "requested": n}
	if st, err := os.Stat(logPath); err == nil {
		out["size"] = st.Size()
		out["mtime"] = st.ModTime().Unix()
	}
	// Read only the tail: the log can be megabytes, and the module page
	// only ever shows the last n lines.
	b, err := readLogTail(logPath, 1024*1024)
	if err != nil {
		out["lines"] = ""
		return out
	}
	s := strings.TrimRight(string(b), "\n")
	if s == "" {
		out["lines"] = ""
		return out
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out["lines"] = strings.Join(lines, "\n") + "\n"
	return out
}

func readLogTail(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := st.Size() - maxBytes
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if start > 0 {
		// Drop the partial first line left by the seek.
		if i := strings.IndexByte(string(b), '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return b, nil
}

func clearLogs() map[string]any {
	_ = os.WriteFile(logPath, nil, 0o644)
	_ = os.Remove(logPath + ".1")
	logLine("ctl", "日志已清空")
	return map[string]any{"ok": true, "message": "日志已清空"}
}

func actionCommand() {
	lock := lockControl()
	defer unlockControl(lock)
	st := statusPayload()
	if st.Healthy {
		fmt.Printf("ZakoAI Proxy 运行中\n地址: %s\n端口: %d\n版本: %s\n", st.ConsoleURL, st.Port, st.Version)
		return
	}
	rt, err := startInternal(false)
	if err != nil {
		fmt.Printf("启动失败: %s\n", err.Error())
		return
	}
	fmt.Printf("ZakoAI Proxy 已启动\n地址: http://127.0.0.1:%d/\n端口: %d\n版本: %s\n", rt.Port, rt.Port, rt.Version)
}
