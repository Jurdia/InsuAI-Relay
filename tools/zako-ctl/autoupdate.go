package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const autoUpdateInterval = 6 * time.Hour

// autoUpdateOnce is run by a separate process so it can stop and restart the
// supervisor without killing itself.
func autoUpdateOnce() (map[string]any, error) {
	cfg := loadConfig()
	if !cfg.AutoUpdate {
		return map[string]any{"ok": true, "skipped": "自动更新已关闭"}, nil
	}
	if strings.TrimSpace(cfg.UpdateManifest) == "" {
		return map[string]any{"ok": true, "skipped": "未配置模块更新源"}, nil
	}
	rt := readRuntime()
	if rt.PID <= 0 || !procAlive(rt.PID, "zakoai-proxy") || !procAlive(rt.SupervisorPID, "zako-ctl") {
		return map[string]any{"ok": true, "skipped": "服务未运行"}, nil
	}
	res := checkUpdate()
	if !res.Module.Available || res.Module.UpstreamVersion == "" {
		return map[string]any{"ok": true, "skipped": "上游源码已是最新", "upstream": res.CurrentUpstream, "latest": res.Upstream.Version}, nil
	}
	logLine("autoupdate", "发现上游源码 %s，开始自动更新", res.Module.UpstreamVersion)
	out, err := updateApply("manifest")
	if err != nil {
		logLine("autoupdate", "自动更新失败: %v", err)
		return map[string]any{"ok": false, "error": err.Error()}, err
	}
	return out, nil
}

// autoUpdateScheduler runs inside the supervisor. It launches a detached
// updater process so the update can stop this supervisor and start a new one.
func autoUpdateScheduler(ctx context.Context) {
	if !sleepCtx(ctx, 5*time.Minute) {
		return
	}
	for {
		cfg := loadConfig()
		if cfg.AutoUpdate && strings.TrimSpace(cfg.UpdateManifest) != "" {
			cmd := exec.Command(ctlPath(), "autoupdate")
			cmd.Env = os.Environ()
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if err := cmd.Start(); err != nil {
				logLine("autoupdate", "启动自动更新进程失败: %v", err)
			} else {
				_ = cmd.Process.Release()
			}
		}
		if !sleepCtx(ctx, autoUpdateInterval) {
			return
		}
	}
}

func autoUpdateSummary() string {
	cfg := loadConfig()
	if !cfg.AutoUpdate {
		return "自动更新已关闭"
	}
	if strings.TrimSpace(cfg.UpdateManifest) == "" {
		return "自动更新已开启，但未配置更新源"
	}
	return fmt.Sprintf("每 %s 检查上游源码", autoUpdateInterval)
}
