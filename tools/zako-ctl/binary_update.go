package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// validateBinaryBundle checks the Magpie-style payload: a prebuilt proxy,
// the built web console, and an upstream VERSION file. Module scripts and the
// module WebUI stay untouched.
func validateBinaryBundle(dir, requiredUpstream string) (ModuleInfo, error) {
	var info ModuleInfo
	proxy := filepath.Join(dir, "zakoai-proxy")
	if st, err := os.Stat(proxy); err != nil || !st.Mode().IsRegular() {
		proxy = filepath.Join(dir, "bin", "zakoai-proxy")
	}
	st, err := os.Stat(proxy)
	if err != nil || !st.Mode().IsRegular() || st.Size() < 1024*1024 {
		return info, errors.New("二进制包缺少有效的 zakoai-proxy")
	}
	f, err := os.Open(proxy)
	if err != nil {
		return info, err
	}
	head := make([]byte, 4)
	_, _ = io.ReadFull(f, head)
	_ = f.Close()
	if string(head) != "\x7fELF" {
		return info, errors.New("二进制包中的 zakoai-proxy 不是有效的 ELF")
	}
	console := filepath.Join(dir, "console", "index.html")
	if st, err := os.Stat(console); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return info, errors.New("二进制包缺少 console/index.html")
	}
	versionBytes, err := os.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		return info, errors.New("二进制包缺少 VERSION")
	}
	info.Upstream = strings.TrimSpace(string(versionBytes))
	if requiredUpstream != "" {
		if info.Upstream == "" {
			return info, errors.New("二进制包 VERSION 为空")
		}
		if versionCompare(info.Upstream, requiredUpstream) < 0 {
			return info, fmt.Errorf("二进制包上游版本 %s 低于清单要求 %s", info.Upstream, requiredUpstream)
		}
	}
	return info, nil
}

func applyBinaryBundle(dir string) error {
	proxySrc := filepath.Join(dir, "zakoai-proxy")
	if _, err := os.Stat(proxySrc); err != nil {
		proxySrc = filepath.Join(dir, "bin", "zakoai-proxy")
	}
	proxyDst := filepath.Join(modDir, "bin", "zakoai-proxy")
	tmp := proxyDst + ".new"
	if err := copyFile(proxySrc, tmp, 0o755); err != nil {
		return fmt.Errorf("写入 zakoai-proxy 失败: %w", err)
	}
	if err := os.Rename(tmp, proxyDst); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("替换 zakoai-proxy 失败: %w", err)
	}
	consoleSrc := filepath.Join(dir, "console")
	consoleDst := filepath.Join(modDir, "console")
	if err := os.RemoveAll(consoleDst); err != nil {
		return err
	}
	if err := copyTreeContents(consoleSrc, consoleDst); err != nil {
		return fmt.Errorf("替换 console 失败: %w", err)
	}
	versionBytes, err := os.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(modDir, "VERSION"), versionBytes, 0o644)
}

func finishBinaryUpdate(extractDir string, info ModuleInfo, requiredUpstream, sum string) (map[string]any, error) {
	newInfo, err := validateBinaryBundle(extractDir, requiredUpstream)
	if err != nil {
		logLine("update", "二进制包校验失败: %v", err)
		return nil, err
	}
	backup, err := backupModule(info.Version, info.VersionCode)
	if err != nil {
		return nil, fmt.Errorf("备份当前模块失败: %w", err)
	}
	logLine("update", "已备份当前模块到 %s", backup)
	if _, err := stopInternal(); err != nil {
		return nil, fmt.Errorf("停止旧版本失败: %w", err)
	}
	if err := applyBinaryBundle(extractDir); err != nil {
		logLine("update", "替换二进制/console 失败，正在回滚: %v", err)
		if _, rbErr := rollbackUpdate(backup); rbErr != nil {
			return nil, fmt.Errorf("替换失败: %v；回滚也失败: %v", err, rbErr)
		}
		return nil, fmt.Errorf("替换失败，已回滚: %w", err)
	}
	rt, startErr := startInternal(false)
	if startErr != nil {
		logLine("update", "新二进制启动失败，正在回滚: %v", startErr)
		if _, rbErr := rollbackUpdate(backup); rbErr != nil {
			return nil, fmt.Errorf("启动失败: %v；回滚也失败: %v", startErr, rbErr)
		}
		return nil, fmt.Errorf("新二进制启动失败，已回滚: %w", startErr)
	}
	_ = os.Remove(filepath.Join(dataDir, "update", "package.zip"))
	_ = os.RemoveAll(extractDir)
	_ = os.Remove(updateCachePath)
	logLine("update", "二进制更新成功: 上游 %s -> %s", info.Upstream, newInfo.Upstream)
	return map[string]any{
		"ok":           true,
		"mode":         "binary",
		"message":      fmt.Sprintf("已更新到上游源码 %s，服务已重启；模块脚本保持不变", newInfo.Upstream),
		"old_upstream": info.Upstream,
		"new_upstream": newInfo.Upstream,
		"old_version":  info.Version,
		"new_version":  info.Version,
		"backup":       backup,
		"sha256":       sum,
		"runtime":      rt,
	}, nil
}
