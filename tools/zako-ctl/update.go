package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type UpdateManifest struct {
	Version         string `json:"version"`
	VersionCode     int    `json:"versionCode"`
	UpstreamVersion string `json:"upstreamVersion"`
	Mode            string `json:"mode"`
	URL             string `json:"url"`
	SHA256          string `json:"sha256"`
	Changelog       string `json:"changelog"`
	MinUpstream     string `json:"minUpstream,omitempty"`
}

type UpstreamInfo struct {
	Version     string `json:"version"`
	URL         string `json:"url"`
	PublishedAt string `json:"published_at"`
	Notes       string `json:"notes"`
	Newer       bool   `json:"newer"`
	Error       string `json:"error"`
}

type ModuleUpdateInfo struct {
	Configured      bool   `json:"configured"`
	Available       bool   `json:"available"`
	Version         string `json:"version"`
	VersionCode     int    `json:"version_code"`
	UpstreamVersion string `json:"upstream_version"`
	URL             string `json:"url"`
	SHA256          string `json:"sha256"`
	Changelog       string `json:"changelog"`
	Error           string `json:"error"`
}

type LocalPackage struct {
	Path        string `json:"path"`
	Version     string `json:"version"`
	VersionCode int    `json:"version_code"`
	Newer       bool   `json:"newer"`
	Modified    int64  `json:"modified"`
}

type CheckResult struct {
	OK                 bool             `json:"ok"`
	CheckedAt          int64            `json:"checked_at"`
	CurrentModule      string           `json:"current_module"`
	CurrentVersionCode int              `json:"current_version_code"`
	CurrentUpstream    string           `json:"current_upstream"`
	Upstream           UpstreamInfo     `json:"upstream"`
	Module             ModuleUpdateInfo `json:"module"`
	Error              string           `json:"error,omitempty"`
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func fetchUpstream(ctx context.Context, current string) UpstreamInfo {
	info := UpstreamInfo{}
	api := strings.TrimSpace(os.Getenv("ZAKO_UPSTREAM_API"))
	if api == "" {
		api = upstreamAPI
	}
	client := newHTTPClient(12 * time.Second)
	var payload struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
	}
	if err := httpGetJSON(ctx, client, api, 1024*1024, &payload); err != nil {
		info.Error = err.Error()
		return info
	}
	version := strings.TrimPrefix(strings.TrimSpace(payload.TagName), "v")
	if version == "" {
		info.Error = "上游返回了空版本号"
		return info
	}
	info.Version = version
	info.URL = payload.HTMLURL
	info.PublishedAt = payload.PublishedAt
	info.Notes = truncateText(payload.Body, 1200)
	info.Newer = versionCompare(version, current) > 0
	return info
}

func fetchManifest(ctx context.Context, rawURL string) (UpdateManifest, error) {
	var m UpdateManifest
	if !validHTTPURL(rawURL) {
		return m, errors.New("更新源不是有效的 http(s) 链接")
	}
	client := newHTTPClient(12 * time.Second)
	if err := httpGetJSON(ctx, client, rawURL, 512*1024, &m); err != nil {
		return m, err
	}
	m.Version = strings.TrimSpace(m.Version)
	m.UpstreamVersion = strings.TrimSpace(m.UpstreamVersion)
	m.Mode = strings.ToLower(strings.TrimSpace(m.Mode))
	m.URL = strings.TrimSpace(m.URL)
	m.SHA256 = strings.ToLower(strings.TrimSpace(m.SHA256))
	if m.Mode == "binary" && m.UpstreamVersion == "" {
		return m, errors.New("二进制更新源缺少 upstreamVersion")
	}
	if m.UpstreamVersion == "" && m.VersionCode <= 0 {
		return m, errors.New("更新源缺少 upstreamVersion 或 versionCode")
	}
	if !validHTTPURL(m.URL) {
		return m, errors.New("更新源中的更新包链接无效")
	}
	if len(m.SHA256) != 64 {
		return m, errors.New("更新源缺少有效的 sha256")
	}
	if _, err := hex.DecodeString(m.SHA256); err != nil {
		return m, errors.New("更新源 sha256 格式无效")
	}
	return m, nil
}

func localUpdateDirs() []string {
	if raw := strings.TrimSpace(os.Getenv("ZAKO_LOCAL_UPDATE_DIRS")); raw != "" {
		var dirs []string
		for _, d := range strings.Split(raw, ":") {
			if d = strings.TrimSpace(d); d != "" {
				dirs = append(dirs, d)
			}
		}
		return dirs
	}
	return []string{"/sdcard/Download", "/storage/emulated/0/Download", "/sdcard/Download/DSH-Go"}
}

func inspectZipModule(zipPath string) (ModuleInfo, bool) {
	var info ModuleInfo
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return info, false
	}
	defer r.Close()
	for _, f := range r.File {
		if strings.TrimPrefix(f.Name, "./") != "module.prop" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return info, false
		}
		data, err := io.ReadAll(io.LimitReader(rc, 64*1024))
		_ = rc.Close()
		if err != nil {
			return info, false
		}
		props := parseProps(string(data))
		vc, _ := strconv.Atoi(props["versionCode"])
		if props["id"] != moduleID || props["version"] == "" || vc <= 0 {
			return info, false
		}
		info = ModuleInfo{ID: props["id"], Name: props["name"], Version: props["version"], VersionCode: vc}
		return info, true
	}
	return info, false
}

func scanLocalPackages(currentCode int) []LocalPackage {
	seen := map[string]bool{}
	var out []LocalPackage
	for _, dir := range localUpdateDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := strings.ToLower(entry.Name())
			if !strings.HasSuffix(name, ".zip") || !strings.Contains(name, "zako") {
				continue
			}
			full := filepath.Join(dir, entry.Name())
			if seen[full] {
				continue
			}
			seen[full] = true
			info, ok := inspectZipModule(full)
			if !ok {
				continue
			}
			mod := int64(0)
			if st, err := entry.Info(); err == nil {
				mod = st.ModTime().Unix()
			}
			out = append(out, LocalPackage{
				Path: full, Version: info.Version, VersionCode: info.VersionCode,
				Newer: info.VersionCode > currentCode, Modified: mod,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].VersionCode != out[j].VersionCode {
			return out[i].VersionCode > out[j].VersionCode
		}
		return out[i].Modified > out[j].Modified
	})
	if len(out) > 5 {
		out = out[:5]
	}
	if out == nil {
		out = []LocalPackage{}
	}
	return out
}

func checkUpdate() CheckResult {
	ensureDirs()
	ensureConfigFile()
	info := moduleInfo()
	cfg := loadConfig()
	ctx := context.Background()
	res := CheckResult{
		OK: true, CheckedAt: time.Now().Unix(),
		CurrentModule: info.Version, CurrentVersionCode: info.VersionCode,
		CurrentUpstream: info.Upstream,
	}
	res.Upstream = fetchUpstream(ctx, info.Upstream)
	if strings.TrimSpace(cfg.UpdateManifest) == "" {
		res.Module = ModuleUpdateInfo{Configured: false}
	} else {
		res.Module = ModuleUpdateInfo{Configured: true}
		m, err := fetchManifest(ctx, cfg.UpdateManifest)
		if err != nil {
			res.Module.Error = err.Error()
		} else {
			res.Module.Version = m.Version
			res.Module.VersionCode = m.VersionCode
			res.Module.UpstreamVersion = m.UpstreamVersion
			res.Module.URL = m.URL
			res.Module.SHA256 = m.SHA256
			res.Module.Changelog = truncateText(m.Changelog, 800)
			if m.UpstreamVersion != "" {
				res.Module.Available = versionCompare(m.UpstreamVersion, info.Upstream) > 0
			} else {
				res.Module.Available = m.VersionCode > info.VersionCode
			}
		}
	}
	if b, err := json.MarshalIndent(res, "", "  "); err == nil {
		_ = atomicWrite(updateCachePath, append(b, '\n'), 0o644)
	}
	return res
}

func isMarker(name string) bool {
	switch name {
	case "disable", "remove", "skip_mount", "update":
		return true
	}
	return false
}

func executablePath(rel string) bool {
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "./")
	return strings.HasPrefix(rel, "bin/") || strings.HasSuffix(rel, ".sh")
}

func copyFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, perm)
}

func copyTreeContents(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == src {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("拒绝复制符号链接: %s", rel)
		}
		perm := os.FileMode(0o644)
		if info.Mode().Perm()&0o111 != 0 || executablePath(rel) {
			perm = 0o755
		}
		return copyFile(p, filepath.Join(dst, rel), perm)
	})
}

func backupModule(version string, code int) (string, error) {
	stamp := time.Now().Format("20060102-150405")
	safe := strings.NewReplacer("/", "_", " ", "_", ":", "_").Replace(version)
	dir := filepath.Join(dataDir, "backups", fmt.Sprintf("%s-v%d-%s", stamp, code, safe))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := copyTreeContents(modDir, dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	// Keep only the three newest backups.
	entries, _ := os.ReadDir(filepath.Join(dataDir, "backups"))
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for len(names) > 3 {
		_ = os.RemoveAll(filepath.Join(dataDir, "backups", names[0]))
		names = names[1:]
	}
	return dir, nil
}

// replaceModule swaps all module files except KernelSU control markers. It
// removes old files first so replacing the running zako-ctl binary never hits
// ETXTBSY.
func replaceModule(srcDir string) error {
	type savedFile struct {
		name string
		data []byte
		mode os.FileMode
	}
	var keep []savedFile
	for _, name := range []string{"disable", "remove", "skip_mount", "update"} {
		p := filepath.Join(modDir, name)
		if b, err := os.ReadFile(p); err == nil {
			mode := os.FileMode(0o644)
			if st, err := os.Stat(p); err == nil {
				mode = st.Mode().Perm()
			}
			keep = append(keep, savedFile{name, b, mode})
		}
	}
	entries, err := os.ReadDir(modDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if isMarker(e.Name()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(modDir, e.Name())); err != nil {
			return err
		}
	}
	if err := copyTreeContents(srcDir, modDir); err != nil {
		return err
	}
	for _, k := range keep {
		_ = os.WriteFile(filepath.Join(modDir, k.name), k.data, k.mode)
	}
	return nil
}

func extractZip(zipPath, dest string, maxTotal int64) error {
	_ = os.RemoveAll(dest)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("更新包不是有效的 zip: %w", err)
	}
	defer r.Close()
	var total int64
	for _, f := range r.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if name == "" || strings.HasSuffix(name, "/") || f.FileInfo().IsDir() {
			continue
		}
		if strings.HasPrefix(name, "__MACOSX/") || strings.Contains(name, "/__MACOSX/") {
			continue
		}
		clean := path.Clean(name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return fmt.Errorf("更新包含非法路径: %s", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("更新包包含符号链接: %s", f.Name)
		}
		target := filepath.Join(dest, filepath.FromSlash(clean))
		rel, err := filepath.Rel(dest, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("更新包含非法路径: %s", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		perm := os.FileMode(0o644)
		if f.Mode().Perm()&0o111 != 0 || executablePath(clean) {
			perm = 0o755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			_ = rc.Close()
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, maxTotal-total+1))
		closeErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		total += written
		if total > maxTotal {
			return errors.New("更新包解压后体积过大")
		}
		_ = os.Chmod(target, perm)
	}
	return nil
}

func validateExtracted(dir string, currentCode int, requireNewer bool, requiredUpstream string) (ModuleInfo, error) {
	var info ModuleInfo
	b, err := os.ReadFile(filepath.Join(dir, "module.prop"))
	if err != nil {
		return info, errors.New("更新包缺少 module.prop")
	}
	props := parseProps(string(b))
	if props["id"] != moduleID {
		return info, fmt.Errorf("更新包模块 ID 不匹配: %q", props["id"])
	}
	vc, err := strconv.Atoi(props["versionCode"])
	if err != nil || vc <= 0 {
		return info, errors.New("更新包 versionCode 无效")
	}
	if props["version"] == "" {
		return info, errors.New("更新包缺少 version")
	}
	if requiredUpstream == "" {
		if requireNewer && vc <= currentCode {
			return info, fmt.Errorf("更新包版本不比当前版本新 (versionCode %d <= %d)", vc, currentCode)
		}
		if !requireNewer && vc < currentCode {
			return info, fmt.Errorf("更新包版本低于当前版本 (versionCode %d < %d)", vc, currentCode)
		}
	}
	required := []string{
		"service.sh", "bin/zakoai-proxy", "bin/zako-ctl", "bin/zakoctl.sh",
		"webroot/index.html", "console/index.html",
	}
	for _, rel := range required {
		st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return info, fmt.Errorf("更新包缺少必要文件: %s", rel)
		}
	}
	proxyFile, err := os.Open(filepath.Join(dir, "bin", "zakoai-proxy"))
	if err != nil {
		return info, err
	}
	head := make([]byte, 4)
	_, _ = io.ReadFull(proxyFile, head)
	_ = proxyFile.Close()
	if string(head) != "\x7fELF" {
		return info, errors.New("更新包中的 zakoai-proxy 不是有效的 ELF 可执行文件")
	}
	info = ModuleInfo{ID: props["id"], Name: props["name"], Version: props["version"], VersionCode: vc}
	if ub, err := os.ReadFile(filepath.Join(dir, "VERSION")); err == nil {
		info.Upstream = strings.TrimSpace(string(ub))
	}
	if requiredUpstream != "" {
		if info.Upstream == "" {
			return info, errors.New("更新包缺少 VERSION（上游源码版本）")
		}
		if versionCompare(info.Upstream, requiredUpstream) < 0 {
			return info, fmt.Errorf("更新包上游版本 %s 低于清单要求 %s", info.Upstream, requiredUpstream)
		}
	}
	return info, nil
}

func downloadPackage(ctx context.Context, client *http.Client, url, dest, expectedSHA string, maxBytes int64) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "InsuAI-Relay/"+moduleInfo().Version)
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("下载更新包返回 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return "", 0, errors.New("更新包超过大小限制")
	}
	part := dest + ".part"
	_ = os.Remove(part)
	out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", 0, err
	}
	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, hasher), io.LimitReader(resp.Body, maxBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(part)
		return "", 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(part)
		return "", 0, closeErr
	}
	if n > maxBytes {
		_ = os.Remove(part)
		return "", 0, errors.New("更新包超过大小限制")
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && !strings.EqualFold(sum, expectedSHA) {
		_ = os.Remove(part)
		return "", 0, errors.New("更新包 sha256 校验失败")
	}
	if err := os.Rename(part, dest); err != nil {
		_ = os.Remove(part)
		return "", 0, err
	}
	return sum, n, nil
}

func copyPackage(src, dest string, maxBytes int64) (string, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	_ = os.Remove(dest)
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", 0, err
	}
	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, hasher), io.LimitReader(in, maxBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dest)
		return "", 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dest)
		return "", 0, closeErr
	}
	if n > maxBytes {
		_ = os.Remove(dest)
		return "", 0, errors.New("更新包超过大小限制")
	}
	return hex.EncodeToString(hasher.Sum(nil)), n, nil
}

func rollbackUpdate(backup string) (Runtime, error) {
	_, _ = stopInternal()
	if err := replaceModule(backup); err != nil {
		return Runtime{}, fmt.Errorf("回滚文件失败: %w", err)
	}
	rt, err := startInternal(false)
	if err != nil {
		return rt, fmt.Errorf("回滚后启动旧版本失败: %w", err)
	}
	return rt, nil
}

func updateApply(source string) (map[string]any, error) {
	ensureDirs()
	info := moduleInfo()
	cfg := loadConfig()
	ctx := context.Background()

	var packagePath, downloadURL, expectedSHA, label string
	var requiredUpstream string
	binaryMode := false
	requireNewer := false
	switch {
	case source == "" || source == "manifest":
		if strings.TrimSpace(cfg.UpdateManifest) == "" {
			return nil, errors.New("尚未配置模块更新源，请在设置中填写 update.json 地址")
		}
		m, err := fetchManifest(ctx, cfg.UpdateManifest)
		if err != nil {
			return nil, fmt.Errorf("读取更新源失败: %w", err)
		}
		binaryMode = m.Mode == "binary"
		if m.UpstreamVersion != "" {
			if versionCompare(m.UpstreamVersion, info.Upstream) <= 0 {
				return nil, fmt.Errorf("当前上游源码已是最新（%s）", info.Upstream)
			}
			requiredUpstream = m.UpstreamVersion
			requireNewer = false
			label = m.UpstreamVersion
		} else {
			if m.VersionCode <= info.VersionCode {
				return nil, fmt.Errorf("当前已是最新版本（%s）", info.Version)
			}
			requireNewer = true
			label = m.Version
		}
		downloadURL = m.URL
		expectedSHA = m.SHA256
	case source == "local":
		pkgs := scanLocalPackages(info.VersionCode)
		var chosen *LocalPackage
		for i := range pkgs {
			if pkgs[i].Newer {
				chosen = &pkgs[i]
				break
			}
		}
		if chosen == nil {
			return nil, errors.New("未在下载目录找到更新的模块安装包（zakoai-proxy-ksu-*.zip）")
		}
		packagePath = chosen.Path
		label = chosen.Version
	case strings.HasPrefix(source, "local:"):
		packagePath = strings.TrimPrefix(source, "local:")
		if st, err := os.Stat(packagePath); err != nil || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("更新包不存在: %s", packagePath)
		}
		label = filepath.Base(packagePath)
	case validHTTPURL(source):
		downloadURL = source
		label = filepath.Base(source)
	default:
		packagePath = source
		if st, err := os.Stat(packagePath); err != nil || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("更新包不存在: %s", packagePath)
		}
		label = filepath.Base(packagePath)
	}

	const maxPackage = int64(256 * 1024 * 1024)
	const maxExtract = int64(400 * 1024 * 1024)
	workDir := filepath.Join(dataDir, "update")
	_ = os.MkdirAll(workDir, 0o755)
	localZip := filepath.Join(workDir, "package.zip")
	extractDir := filepath.Join(workDir, "extract")

	logLine("update", "开始手动更新: %s (当前模块 %s / 上游 %s)", label, info.Version, info.Upstream)
	var sum string
	var size int64
	var err error
	if downloadURL != "" {
		client := newHTTPClient(0)
		dctx, cancel := context.WithTimeout(ctx, 180*time.Second)
		sum, size, err = downloadPackage(dctx, client, downloadURL, localZip, expectedSHA, maxPackage)
		cancel()
		if err != nil {
			logLine("update", "下载失败: %v", err)
			return nil, fmt.Errorf("下载更新包失败: %w", err)
		}
		packagePath = localZip
	} else {
		sum, size, err = copyPackage(packagePath, localZip, maxPackage)
		if err != nil {
			logLine("update", "复制更新包失败: %v", err)
			return nil, fmt.Errorf("读取更新包失败: %w", err)
		}
		if expectedSHA != "" && !strings.EqualFold(sum, expectedSHA) {
			_ = os.Remove(localZip)
			return nil, errors.New("更新包 sha256 校验失败")
		}
		packagePath = localZip
	}
	logLine("update", "更新包就绪: %d bytes sha256=%s", size, sum)
	if err := extractZip(packagePath, extractDir, maxExtract); err != nil {
		logLine("update", "解压失败: %v", err)
		return nil, err
	}
	if binaryMode {
		return finishBinaryUpdate(extractDir, info, requiredUpstream, sum)
	}
	newInfo, err := validateExtracted(extractDir, info.VersionCode, requireNewer, requiredUpstream)
	if err != nil {
		logLine("update", "校验失败: %v", err)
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
	if err := replaceModule(extractDir); err != nil {
		logLine("update", "写入新版本失败，正在回滚: %v", err)
		if _, rbErr := rollbackUpdate(backup); rbErr != nil {
			logLine("update", "回滚失败: %v", rbErr)
			return nil, fmt.Errorf("写入新版本失败: %v；回滚也失败: %v", err, rbErr)
		}
		return nil, fmt.Errorf("写入新版本失败，已回滚: %w", err)
	}
	rt, startErr := startInternal(false)
	if startErr != nil {
		logLine("update", "新版本启动失败，正在回滚: %v", startErr)
		if _, rbErr := rollbackUpdate(backup); rbErr != nil {
			return nil, fmt.Errorf("新版本启动失败: %v；回滚也失败: %v", startErr, rbErr)
		}
		return nil, fmt.Errorf("新版本启动失败，已回滚到 %s: %w", info.Version, startErr)
	}
	_ = os.Remove(localZip)
	_ = os.RemoveAll(extractDir)
	_ = os.Remove(updateCachePath)
	logLine("update", "更新成功: 模块 %s -> %s / 上游 %s -> %s", info.Version, newInfo.Version, info.Upstream, newInfo.Upstream)
	message := fmt.Sprintf("已更新到 %s，服务已重启；请重新打开模块页面", newInfo.Version)
	if requiredUpstream != "" {
		message = fmt.Sprintf("已更新到上游源码 %s，服务已重启；请重新打开模块页面", newInfo.Upstream)
	}
	return map[string]any{
		"ok":          true,
		"message":     message,
		"old_version": info.Version, "new_version": newInfo.Version,
		"old_version_code": info.VersionCode, "new_version_code": newInfo.VersionCode,
		"old_upstream": info.Upstream, "new_upstream": newInfo.Upstream,
		"backup": backup, "sha256": sum, "runtime": rt,
	}, nil
}
