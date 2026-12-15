(function () {
  "use strict";

  var BIN = "/data/adb/modules/zakoai_proxy/bin/zakoctl.sh";
  var KSU = !!(window.ksu && typeof window.ksu.exec === "function");
  var state = {
    status: null,
    config: null,
    check: null,
    checking: false,
    checkError: "",
    busy: false,
    view: "status",
    liveFollow: false,
    liveTimer: null,
    logsLoaded: false,
    bannerDismissed: false,
    toastTimer: null
  };

  function $(id) { return document.getElementById(id); }
  function text(id, value) {
    var el = $(id);
    if (el) el.textContent = value == null ? "" : String(value);
  }
  function setDot(id, ok) {
    var el = $(id);
    if (el) el.classList.toggle("dot-off", !ok);
  }
  function show(el, visible) {
    if (!el) return;
    el.classList.toggle("hidden", !visible);
  }
  function q(value) {
    return "'" + String(value == null ? "" : value).replace(/'/g, "'\\''") + "'";
  }
  function prettyURL(value) {
    if (!value) return "—";
    return String(value).replace(/^https?:\/\//, "").replace(/\/$/, "");
  }
  function formatUptime(sec) {
    sec = Number(sec) || 0;
    if (sec <= 0) return "—";
    var d = Math.floor(sec / 86400);
    var h = Math.floor((sec % 86400) / 3600);
    var m = Math.floor((sec % 3600) / 60);
    var s = sec % 60;
    if (d > 0) return d + " 天 " + h + " 小时";
    if (h > 0) return h + " 小时 " + m + " 分";
    if (m > 0) return m + " 分 " + s + " 秒";
    return s + " 秒";
  }
  function toast(message, kind) {
    var el = $("toast");
    if (!el) return;
    el.textContent = message || "";
    el.classList.toggle("error", kind === "error");
    el.classList.add("show");
    clearTimeout(state.toastTimer);
    state.toastTimer = setTimeout(function () { el.classList.remove("show"); }, 3000);
  }

  function execRaw(command, timeoutMs) {
    return new Promise(function (resolve, reject) {
      if (!KSU) {
        reject(new Error("no-ksu"));
        return;
      }
      var name = "__zako_cb_" + Date.now() + "_" + Math.floor(Math.random() * 100000);
      var finished = false;
      var timer = setTimeout(function () {
        if (finished) return;
        finished = true;
        try { delete window[name]; } catch (e) {}
        reject(new Error("命令执行超时"));
      }, timeoutMs || 30000);
      window[name] = function (errno, stdout, stderr) {
        if (finished) return;
        finished = true;
        clearTimeout(timer);
        try { delete window[name]; } catch (e) {}
        resolve({ errno: Number(errno) || 0, stdout: stdout || "", stderr: stderr || "" });
      };
      try {
        window.ksu.exec(command, "{}", name);
      } catch (e) {
        finished = true;
        clearTimeout(timer);
        try { delete window[name]; } catch (e2) {}
        reject(e);
      }
    });
  }

  function parseResult(res) {
    var raw = (res.stdout || "").trim();
    var data = null;
    try {
      data = JSON.parse(raw);
    } catch (e) {
      var err = (res.stderr || raw || "命令没有返回结果").trim();
      throw new Error(err);
    }
    if (!data || data.ok === false) {
      throw new Error((data && data.error) || "操作失败");
    }
    return data;
  }

  async function api(command, timeoutMs) {
    if (!KSU) return demoCall(command);
    var res = await execRaw(BIN + " " + command, timeoutMs || 30000);
    return parseResult(res);
  }

  // ---------- preview/demo data ----------
  var demo = {
    status: {
      ok: true, running: true, healthy: true, state: "running",
      port: 1990, configured_port: 1990, port_fixed: false, auto_fallback: true, fallback: false,
      bind_host: "127.0.0.1", lan_enabled: false, lan_ip: "192.168.1.23", lan_url: "",
      local_url: "http://127.0.0.1:1990/", console_url: "http://127.0.0.1:1990/",
      api_url: "http://127.0.0.1:1990/v1", pid: 22814, supervisor_pid: 22795,
      supervisor_alive: true, version: "0.15.0", upstream_version: "0.15.0",
      module_version: "v1.0.5", module_version_code: 10005,
      started_at: Math.floor(Date.now() / 1000) - 7654, uptime_seconds: 7654,
      message: "服务正常", log_path: "/data/adb/zakoai_proxy/logs/zako.log",
      dns: "223.5.5.5, 119.29.29.29", update_manifest: "",
      update: { available: true, module_available: true, module_latest: "0.16.0", upstream_latest: "0.15.0", upstream_newer: false, checked_at: Math.floor(Date.now() / 1000) }
    },
    config: { port: 1990, port_fixed: false, bind_host: "127.0.0.1", autostart: true, auto_update: true, dns_servers: "", update_manifest: "https://github.com/Jurdia/InsuAI-Relay/releases/download/module-latest/binary.json" },
    logs: "2026-12-15 21:16:31 [supervisor] 看护进程启动 pid=22795\n2026-12-15 21:16:31 [supervisor] 代理进程启动 pid=22814 端口=1990 监听=127.0.0.1\n2026-12-15T13:16:31Z  INFO zakoai_proxy: ZakoAI is listening address=127.0.0.1:1990\n2026-12-15 21:16:32 [supervisor] 服务就绪: http://127.0.0.1:1990/ 版本=0.15.0\n",
    check: {
      ok: true, checked_at: Math.floor(Date.now() / 1000),
      current_module: "v1.0.5", current_version_code: 10005, current_upstream: "0.15.0",
      upstream: { version: "0.15.0", url: "https://github.com/mizaawa/ZakoProxyCLI/releases/tag/v0.15.0", published_at: "2026-12-15T07:26:31Z", notes: "上游当前版本。", newer: false, error: "" },
      module: { configured: true, available: true, version: "v1.0.2", version_code: 10002, upstream_version: "0.16.0", url: "https://example.com/zakoai-proxy-ksu-v1.0.1.zip", sha256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", changelog: "修复若干问题，优化端口切换与日志显示。", error: "" }
    }
  };
  function demoSyncUrls() {
    var s = demo.status;
    s.local_url = "http://127.0.0.1:" + s.port + "/";
    s.console_url = s.local_url;
    s.api_url = "http://127.0.0.1:" + s.port + "/v1";
    s.lan_url = s.lan_enabled && s.lan_ip ? "http://" + s.lan_ip + ":" + s.port + "/" : "";
  }
  async function demoCall(command) {
    await new Promise(function (r) { setTimeout(r, 120); });
    var parts = String(command).split(/\s+/);
    var head = parts[0];
    var s = demo.status;
    if (head === "status") {
      s.uptime_seconds = s.running ? 7654 : 0;
      return JSON.parse(JSON.stringify(s));
    }
    if (head === "config") return { ok: true, config: demo.config, module: { id: "zakoai_proxy", version: s.module_version, upstream: s.upstream_version } };
    if (head === "logs") return { ok: true, lines: demo.logs, path: s.log_path, size: demo.logs.length };
    if (head === "clear-logs") { demo.logs = ""; return { ok: true, message: "日志已清空" }; }
    if (head === "check-update") return JSON.parse(JSON.stringify(demo.check));
    if (head === "start" || head === "restart") {
      s.running = true; s.healthy = true; s.state = "running"; s.port = demo.config.port; s.configured_port = demo.config.port;
      s.pid = 22814; s.supervisor_pid = 22795; s.supervisor_alive = true; s.message = "服务正常"; s.fallback = false;
      demoSyncUrls();
      return { ok: true, message: head === "restart" ? "服务已重启" : "服务已启动", runtime: s };
    }
    if (head === "stop") {
      s.running = false; s.healthy = false; s.state = "stopped"; s.pid = 0; s.supervisor_pid = 0; s.supervisor_alive = false; s.message = "服务已停止";
      return { ok: true, message: "服务已停止" };
    }
    if (head === "set-port") {
      var p = parseInt(parts[1], 10);
      demo.config.port = p; demo.config.port_fixed = true;
      s.configured_port = p; s.port = p; s.fallback = false; s.port_fixed = true; s.auto_fallback = false;
      demoSyncUrls();
      return { ok: true, message: "已切换到端口 " + p };
    }
    if (head === "reset-port") {
      demo.config.port = 1990; demo.config.port_fixed = false;
      s.configured_port = 1990; s.port = 1990; s.port_fixed = false; s.auto_fallback = true; s.fallback = false;
      demoSyncUrls();
      return { ok: true, message: "已恢复默认端口" };
    }
    if (head === "set-auto") {
      var auto = parts[1] === "1";
      demo.config.port_fixed = !auto; s.port_fixed = !auto; s.auto_fallback = auto;
      return { ok: true, message: auto ? "已开启自动切换" : "已关闭自动切换" };
    }
    if (head === "set-autostart") {
      demo.config.autostart = parts[1] === "1";
      return { ok: true, autostart: demo.config.autostart, message: "开机自启设置已保存" };
    }
    if (head === "set-auto-update") {
      demo.config.auto_update = parts[1] === "1";
      return { ok: true, auto_update: demo.config.auto_update, message: demo.config.auto_update ? "自动更新已开启" : "自动更新已关闭" };
    }
    if (head === "set-bind") {
      demo.config.bind_host = parts[1];
      s.bind_host = parts[1]; s.lan_enabled = parts[1] === "0.0.0.0"; demoSyncUrls();
      return { ok: true, message: s.lan_enabled ? "已开启局域网共享" : "已关闭局域网共享" };
    }
    if (head === "set-dns") { demo.config.dns_servers = parts.slice(1).join(" "); return { ok: true, message: "DNS 设置已保存" }; }
    if (head === "set-update-manifest") { demo.config.update_manifest = parts.slice(1).join(" "); return { ok: true, message: "模块更新源已保存" }; }
    if (head === "update-apply") {
      s.module_version = "v1.0.5"; s.module_version_code = 10005; s.upstream_version = "0.16.0";
      demo.check.module.available = false; demo.check.current_module = "v1.0.5"; demo.check.current_version_code = 10005; demo.check.current_upstream = "0.16.0";
      return { ok: true, message: "演示更新完成，服务已重启", new_version: "v1.0.1" };
    }
    return { ok: true, message: "演示模式" };
  }

  // ---------- render ----------
  function setHero(mode, eyebrow, title, sub, icon) {
    var hero = $("heroCard");
    hero.className = "hero state-" + mode;
    text("heroEyebrow", eyebrow);
    text("heroTitle", title);
    text("heroSub", sub || "");
    var use = $("heroIcon");
    if (use) use.setAttribute("href", icon || "#i-check");
  }

  function updatePower() {
    var btn = $("powerBtn");
    var use = $("powerIcon");
    if (!btn) return;
    var running = !!(state.status && state.status.running);
    btn.classList.toggle("stopped", !running);
    btn.classList.toggle("busy", state.busy);
    btn.setAttribute("aria-label", running ? "停止服务" : "启动服务");
    if (use) use.setAttribute("href", "#i-power");
  }

  function renderStatus() {
    var s = state.status;
    if (!s) {
      setHero("loading", "正在读取状态", "请稍候", "正在连接本机服务", "#i-loader");
      return;
    }
    if (s.healthy) {
      setHero("running", "运行中 · ZakoAI Proxy", "服务正常", "127.0.0.1:" + s.port + " · zakoai-proxy " + s.version, "#i-check");
    } else if (s.state === "error") {
      setHero("error", "异常 · ZakoAI Proxy", "启动失败", s.message || "请查看日志", "#i-alert");
    } else if (s.running || s.supervisor_alive) {
      setHero("loading", "启动中 · ZakoAI Proxy", "正在启动", s.message || "正在等待服务就绪", "#i-loader");
    } else {
      setHero("stopped", "已停止 · ZakoAI Proxy", "服务未运行", "点击右上角电源启动", "#i-power");
    }

    text("portValue", s.port || s.configured_port || "—");
    if (s.fallback) text("portFoot", "自动回退 · 原端口 " + s.configured_port);
    else if (s.port_fixed) text("portFoot", "固定端口 · " + s.bind_host);
    else text("portFoot", "默认端口 · 占用自动切换");
    text("pidValue", s.pid || "—");
    text("pidFoot", "看护进程 " + (s.supervisor_pid || "—"));

    text("statusLocal", prettyURL(s.local_url));
    text("statusConsole", prettyURL(s.console_url));
    text("statusLan", s.lan_url ? prettyURL(s.lan_url) : "未开启");
    text("statusLanSub", s.lan_url ? "局域网共享已开启" : "局域网共享未开启");

    text("detailVersion", "zakoai-proxy " + (s.version || "—"));
    text("detailModule", s.module_version || "—");
    text("detailMode", s.port_fixed ? "自定义固定端口" : "默认端口自动切换");
    text("detailUptime", formatUptime(s.uptime_seconds));

    var online = !!(s.running && s.healthy);
    setDot("statusLocal", online);
    setDot("statusConsole", online);
    setDot("statusLan", online && !!s.lan_url);

    var msg = s.message || "";
    if (s.dns) msg += (msg ? " · " : "") + "DNS " + s.dns;
    text("statusMessage", msg);
    updatePower();
    renderConnect();
    renderSettingsSummary();
  }

  function renderConnect() {
    var s = state.status;
    if (!s) return;
    var lan = $("lanToggle");
    var auto = $("autoToggle");
    if (lan) lan.checked = !!s.lan_enabled;
    if (auto) auto.checked = !!s.auto_fallback;
    var pi = $("portInput");
    if (pi && document.activeElement !== pi) pi.value = s.configured_port || s.port || 1990;
    if (s.fallback) {
      text("portHint", "配置端口 " + s.configured_port + " 被占用，当前已自动切换到 " + s.port + "。");
    } else if (s.port_fixed) {
      text("portHint", "固定监听端口 " + s.configured_port + "；被占用时不会自动顺延。");
    } else {
      text("portHint", "默认端口 " + s.configured_port + "；被占用时会自动尝试下一个端口。");
    }
    text("connectApi", prettyURL(s.api_url));
    text("connectConsole", prettyURL(s.console_url));
    text("connectLan", s.lan_url ? prettyURL(s.lan_url) : "未开启");
    text("connectLanSub", s.lan_url ? "局域网共享已开启" : "局域网共享未开启");
    var online = !!(s.running && s.healthy);
    setDot("connectApi", online);
    setDot("connectConsole", online);
    setDot("connectLan", online && !!s.lan_url);
    var open = $("openConsoleBtn");
    if (open) open.disabled = !s.running;
  }

  function renderSettingsSummary() {
    var s = state.status;
    var c = state.config;
    if (!s) return;
    text("currentUpstream", s.upstream_version || "—");
    if (c) {
      var at = $("autostartToggle");
      if (at) at.checked = !!c.autostart;
      var au = $("autoUpdateToggle");
      if (au) au.checked = !!c.auto_update;
      var mi = $("manifestInput");
      if (mi && document.activeElement !== mi) mi.value = c.update_manifest || "";
      var di = $("dnsInput");
      if (di && document.activeElement !== di) di.value = c.dns_servers || "";
    }
    if (s.dns) text("dnsCurrent", "当前生效：" + s.dns);
  }

  function hasUpdate() {
    if (state.check) {
      if (state.check.module && state.check.module.available) return true;
      if (state.check.upstream && state.check.upstream.newer) return true;
      return false;
    }
    return !!(state.status && state.status.update && state.status.update.available);
  }

  function renderUpdate() {
    var s = state.status;
    var check = state.check;
    var pill = $("updatePill");
    if (!s) return;
    text("currentUpstream", s.upstream_version || "—");

    var pillText = "检查中";
    var pillClass = "version-pill";
    var stateText = "正在检查上游源码…";
    var notes = "";
    var available = false;
    var latest = "";

    if (state.checking) {
      pillText = "检查中";
    } else if (state.checkError) {
      pillText = "检查失败";
      pillClass += " error";
      stateText = state.checkError;
    } else if (check) {
      var mod = check.module || {};
      var up = check.upstream || {};
      if (mod.available) {
        available = true;
        latest = mod.upstream_version || mod.version || "";
        pillText = "上游新版";
        pillClass += " new";
        stateText = "上游源码 " + latest + " 已有自动构建的模块包（当前 " + s.upstream_version + "）。";
        notes = mod.changelog || "";
      } else if (up.newer) {
        available = true;
        latest = up.version || "";
        pillText = "上游新版";
        pillClass += " new";
        stateText = "上游源码 " + (up.version || "") + " 已发布，自动构建模块包尚未就绪；同步完成后这里会出现更新。";
        notes = up.notes || "";
      } else if (mod.configured && mod.error) {
        pillText = "更新源异常";
        pillClass += " error";
        stateText = "更新源读取失败：" + mod.error;
      } else if (up.error) {
        pillText = "上游检查失败";
        pillClass += " error";
        stateText = up.error;
      } else {
        pillText = "已是最新";
        stateText = "上游源码已是最新（" + (s.upstream_version || "—") + "）。";
      }
    } else if (s.update && s.update.available) {
      available = true;
      latest = s.update.module_latest || s.update.upstream_latest || "";
      pillText = "有新版本";
      pillClass += " new";
      stateText = "发现上游源码新版本 " + latest + "，点击下方检查详情。";
    }

    if (pill) { pill.textContent = pillText; pill.className = pillClass; }
    text("updateState", stateText);
    var notesEl = $("updateNotes");
    if (notesEl) {
      notesEl.textContent = notes;
      show(notesEl, !!notes);
    }
    var btn = $("upgradeBtn");
    var label = $("upgradeLabel");
    if (label) {
      if (check && check.module && check.module.available) {
        label.textContent = "更新到上游 " + (check.module.upstream_version || check.module.version || latest);
      } else if (check && check.upstream && check.upstream.newer) {
        label.textContent = "查看上游 Release";
      } else {
        label.textContent = "更新到上游最新版";
      }
    }
    if (btn) {
      btn.classList.toggle("available", !!(check && check.module && check.module.available));
      btn.disabled = state.busy || state.checking;
    }
  }

  function renderBanner() {
    var banner = $("updateBanner");
    if (!banner) return;
    if (state.bannerDismissed || !hasUpdate()) {
      banner.classList.add("hidden");
      renderNavDot();
      return;
    }
    var check = state.check;
    var title = "发现新版本";
    var sub = "";
    if (check && check.module && check.module.available) {
      title = "上游源码新版本 " + (check.module.upstream_version || check.module.version);
      sub = "自动构建的模块包已就绪，可手动更新";
    } else if (check && check.upstream && check.upstream.newer) {
      title = "上游源码新版本 " + check.upstream.version;
      sub = "自动构建模块包尚未就绪";
    } else if (state.status && state.status.update) {
      var u = state.status.update;
      title = "发现上游源码新版本 " + (u.module_latest || u.upstream_latest || "");
      sub = u.module_latest ? "模块包已生成" : "上游更新可用";
    }
    text("ubTitle", title);
    text("ubSub", sub);
    banner.classList.remove("hidden");
    renderNavDot();
  }

  function renderNavDot() {
    var dot = $("navDot");
    if (!dot) return;
    dot.classList.toggle("hidden", !hasUpdate());
  }

  // ---------- actions ----------
  function setBusy(value) {
    state.busy = !!value;
    updatePower();
    var ids = ["savePortBtn", "resetPortBtn", "restartBtn", "refreshBtn", "checkUpdateBtn", "upgradeBtn", "saveManifestBtn", "saveDnsBtn"];
    for (var i = 0; i < ids.length; i++) {
      var el = $(ids[i]);
      if (el) el.disabled = state.busy;
    }
    var open = $("openConsoleBtn");
    if (open && state.status) open.disabled = state.busy || !state.status.running;
    renderUpdate();
  }

  async function refreshStatus(options) {
    options = options || {};
    if (state.busy && !options.force) return;
    try {
      var s = await api("status", 20000);
      state.status = s;
      renderStatus();
      renderBanner();
      renderUpdate();
    } catch (e) {
      if (!options.silent) toast(e.message || "读取状态失败", "error");
    }
  }

  async function refreshConfig() {
    try {
      var c = await api("config", 15000);
      state.config = c.config;
      renderSettingsSummary();
      renderConnect();
    } catch (e) {}
  }

  async function checkForUpdates(manual) {
    if (state.checking || state.busy) return;
    state.checking = true;
    state.checkError = "";
    renderUpdate();
    try {
      var r = await api("check-update", 30000);
      state.check = r;
      state.checking = false;
      renderUpdate();
      renderBanner();
      if (manual) {
        if (r.module && r.module.available) toast("上游源码 " + (r.module.upstream_version || r.module.version) + " 有模块更新");
        else if (r.upstream && r.upstream.newer) toast("上游源码 " + r.upstream.version + " 已发布，自动构建尚未就绪");
        else toast("上游源码已是最新版本");
      }
    } catch (e) {
      state.checking = false;
      state.checkError = e.message || "检查更新失败";
      renderUpdate();
      if (manual) toast(state.checkError, "error");
    }
  }

  async function runAction(label, command, timeout, successMessage, after) {
    if (state.busy) return;
    setBusy(true);
    toast(label);
    try {
      var r = await api(command, timeout || 45000);
      await refreshStatus({ force: true, silent: true });
      await refreshConfig();
      if (after) await after(r);
      toast(r.message || successMessage || "操作完成");
    } catch (e) {
      toast(e.message || "操作失败", "error");
      await refreshStatus({ force: true, silent: true });
    } finally {
      setBusy(false);
      renderStatus();
      renderUpdate();
    }
  }

  function togglePower() {
    if (!state.status || state.busy) return;
    if (state.status.running) runAction("正在停止服务…", "stop", 45000, "服务已停止");
    else runAction("正在启动服务…", "start", 45000, "服务已启动");
  }

  async function openConsole() {
    var s = state.status;
    if (!s || !s.running) { toast("服务未运行，请先启动", "error"); return; }
    var url = s.console_url || ("http://127.0.0.1:" + s.port + "/");
    if (!KSU) { toast("演示模式：" + url); return; }
    if (window.ksu && typeof window.ksu.openWebView === "function") {
      try { window.ksu.openWebView(url); return; } catch (e) {}
    }
    try {
      var res = await execRaw("am start -a android.intent.action.VIEW -d " + q(url), 12000);
      if (res.errno !== 0) throw new Error(res.stderr || "无法打开链接");
    } catch (e) {
      await copyText(url);
      toast("无法直接打开，链接已复制", "error");
    }
  }

  async function copyText(value) {
    if (!value || value === "未开启") return;
    try {
      await navigator.clipboard.writeText(value);
      toast("已复制");
      return;
    } catch (e) {}
    var ta = document.createElement("textarea");
    ta.value = value;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try {
      document.execCommand("copy");
      toast("已复制");
    } catch (e) {
      toast("复制失败", "error");
    }
    document.body.removeChild(ta);
  }

  function copyByKey(key) {
    var s = state.status;
    if (!s) return;
    if (key === "local") copyText(s.local_url);
    else if (key === "console") copyText(s.console_url);
    else if (key === "api") copyText(s.api_url);
    else if (key === "lan") copyText(s.lan_url || "未开启");
  }

  async function fetchLogs(count) {
    try {
      var r = await api("logs " + (count || 100), 20000);
      var box = $("logBox");
      if (box) {
        box.textContent = r.lines || "暂无日志";
        if (state.liveFollow) box.scrollTop = box.scrollHeight;
      }
      state.logsLoaded = true;
      text("logStatus", (r.path || "日志") + (r.size != null ? " · " + r.size + " bytes" : ""));
    } catch (e) {
      toast(e.message || "读取日志失败", "error");
    }
  }

  function toggleLiveFollow() {
    state.liveFollow = !state.liveFollow;
    var btn = $("logFollowBtn");
    if (btn) btn.classList.toggle("active", state.liveFollow);
    if (state.liveFollow) {
      fetchLogs(300);
      if (state.liveTimer) clearInterval(state.liveTimer);
      state.liveTimer = setInterval(function () {
        if (state.view === "settings" && document.visibilityState !== "hidden" && !state.busy) fetchLogs(300);
      }, 2000);
    } else if (state.liveTimer) {
      clearInterval(state.liveTimer);
      state.liveTimer = null;
    }
  }

  async function savePort() {
    var input = $("portInput");
    var p = parseInt(input ? input.value : "", 10);
    if (!p || p < 1 || p > 65535) { toast("端口必须是 1–65535 之间的整数", "error"); return; }
    await runAction("正在切换端口…", "set-port " + p, 60000, "端口已切换");
  }

  function toggleLan() {
    var el = $("lanToggle");
    if (!el) return;
    var host = el.checked ? "0.0.0.0" : "127.0.0.1";
    runAction(el.checked ? "正在开启局域网共享…" : "正在关闭局域网共享…", "set-bind " + host, 60000, "设置已生效");
  }

  function toggleAuto() {
    var el = $("autoToggle");
    if (!el) return;
    runAction(el.checked ? "正在开启自动切换…" : "正在关闭自动切换…", "set-auto " + (el.checked ? "1" : "0"), 60000, "设置已生效");
  }

  function toggleAutostart() {
    var el = $("autostartToggle");
    if (!el) return;
    var on = el.checked ? "1" : "0";
    api("set-autostart " + on, 20000).then(function (r) {
      toast(r.message || "开机自启设置已保存");
      refreshConfig();
    }).catch(function (e) {
      toast(e.message || "保存失败", "error");
      el.checked = !el.checked;
    });
  }

  function toggleAutoUpdate() {
    var el = $("autoUpdateToggle");
    if (!el) return;
    var on = el.checked ? "1" : "0";
    api("set-auto-update " + on, 20000).then(function (r) {
      toast(r.message || "自动更新设置已保存");
      refreshConfig();
    }).catch(function (e) {
      toast(e.message || "保存失败", "error");
      el.checked = !el.checked;
    });
  }

  async function installUpdate(source) {
    if (state.busy) return;
    var updated = false;
    setBusy(true);
    toast("正在安装更新，请勿关闭页面…");
    try {
      var r = await api("update-apply " + source, 240000);
      toast(r.message || "更新完成");
      state.check = null;
      await refreshStatus({ force: true, silent: true });
      await refreshConfig();
      updated = true;
    } catch (e) {
      toast(e.message || "更新失败", "error");
      await refreshStatus({ force: true, silent: true });
    } finally {
      setBusy(false);
    }
    if (updated) checkForUpdates(false);
  }

  function upgrade() {
    var check = state.check;
    if (check && check.module && check.module.available) {
      installUpdate("manifest");
      return;
    }
    if (check && check.upstream && check.upstream.newer) {
      var url = check.upstream.url || ("https://github.com/mizaawa/ZakoProxyCLI/releases/tag/v" + check.upstream.version);
      if (KSU) execRaw("am start -a android.intent.action.VIEW -d " + q(url), 12000).catch(function () { copyText(url); });
      else toast("上游新版本：" + url);
      return;
    }
    toast("当前已是最新版本");
  }

  function saveManifest() {
    var el = $("manifestInput");
    var value = el ? el.value.trim() : "";
    runAction("正在保存更新源…", "set-update-manifest " + q(value), 25000, "更新源已保存", async function () {
      await refreshConfig();
      await checkForUpdates(false);
    });
  }

  function saveDns() {
    var el = $("dnsInput");
    var value = el ? el.value.trim() : "";
    runAction("正在保存 DNS 并重启…", "set-dns " + q(value), 60000, "DNS 设置已保存");
  }

  function switchView(view) {
    state.view = view;
    var views = document.querySelectorAll(".view");
    for (var i = 0; i < views.length; i++) views[i].classList.toggle("active", views[i].id === "view-" + view);
    var tabs = document.querySelectorAll(".tab");
    for (var j = 0; j < tabs.length; j++) tabs[j].classList.toggle("active", tabs[j].getAttribute("data-view") === view);
    if (view === "status") refreshStatus({ silent: true });
    if (view === "settings") {
      if (!state.logsLoaded) fetchLogs(100);
      refreshConfig();
    }
    if (view === "connect") refreshConfig();
    window.scrollTo({ top: 0, behavior: "smooth" });
  }

  // ---------- events ----------
  function bind() {
    var power = $("powerBtn");
    if (power) power.addEventListener("click", togglePower);
    var open = $("openConsoleBtn");
    if (open) open.addEventListener("click", openConsole);
    var copyRows = document.querySelectorAll(".copyable");
    for (var i = 0; i < copyRows.length; i++) {
      (function (row) {
        row.addEventListener("click", function () { copyByKey(row.getAttribute("data-copy")); });
      })(copyRows[i]);
    }
    var lan = $("lanToggle");
    if (lan) lan.addEventListener("change", toggleLan);
    var auto = $("autoToggle");
    if (auto) auto.addEventListener("change", toggleAuto);
    var autostart = $("autostartToggle");
    if (autostart) autostart.addEventListener("change", toggleAutostart);
    var autoUpdate = $("autoUpdateToggle");
    if (autoUpdate) autoUpdate.addEventListener("change", toggleAutoUpdate);
    var savePortBtn = $("savePortBtn");
    if (savePortBtn) savePortBtn.addEventListener("click", savePort);
    var reset = $("resetPortBtn");
    if (reset) reset.addEventListener("click", function () { runAction("正在恢复默认端口…", "reset-port", 60000, "已恢复默认端口"); });
    var restart = $("restartBtn");
    if (restart) restart.addEventListener("click", function () { runAction("正在重启服务…", "restart", 60000, "服务已重启"); });
    var refresh = $("refreshBtn");
    if (refresh) refresh.addEventListener("click", async function () {
      await refreshStatus({ force: true });
      await refreshConfig();
      toast("状态已刷新");
    });
    var logRefresh = $("logRefreshBtn");
    if (logRefresh) logRefresh.addEventListener("click", function () { fetchLogs(100); });
    var logFollow = $("logFollowBtn");
    if (logFollow) logFollow.addEventListener("click", toggleLiveFollow);
    var logClear = $("logClearBtn");
    if (logClear) logClear.addEventListener("click", async function () {
      try { await api("clear-logs", 20000); await fetchLogs(100); toast("日志已清空"); }
      catch (e) { toast(e.message || "清空失败", "error"); }
    });
    var checkBtn = $("checkUpdateBtn");
    if (checkBtn) checkBtn.addEventListener("click", function () { checkForUpdates(true); });
    var upgradeBtn = $("upgradeBtn");
    if (upgradeBtn) upgradeBtn.addEventListener("click", upgrade);
    var saveManifestBtn = $("saveManifestBtn");
    if (saveManifestBtn) saveManifestBtn.addEventListener("click", saveManifest);
    var saveDnsBtn = $("saveDnsBtn");
    if (saveDnsBtn) saveDnsBtn.addEventListener("click", saveDns);
    var tabs = document.querySelectorAll(".tab");
    for (var t = 0; t < tabs.length; t++) {
      (function (tab) {
        tab.addEventListener("click", function () { switchView(tab.getAttribute("data-view")); });
      })(tabs[t]);
    }
    var ubClose = $("ubClose");
    if (ubClose) ubClose.addEventListener("click", function () {
      state.bannerDismissed = true;
      renderBanner();
    });
    var ubAction = $("ubAction");
    if (ubAction) ubAction.addEventListener("click", function () {
      switchView("settings");
      var card = document.querySelector(".update-card");
      if (card) setTimeout(function () { card.scrollIntoView({ behavior: "smooth", block: "center" }); }, 120);
    });
    document.addEventListener("visibilitychange", function () {
      if (document.visibilityState === "visible" && state.view === "status") refreshStatus({ silent: true, force: true });
    });
  }

  async function init() {
    if (!KSU) {
      var note = $("previewNote");
      if (note) note.classList.remove("hidden");
    }
    bind();
    await refreshStatus({ force: true, silent: false });
    await refreshConfig();
    // Cache in status is enough for an immediate badge; do a live check in background.
    checkForUpdates(false);
    setInterval(function () {
      if (document.visibilityState === "visible" && state.view === "status" && !state.busy) refreshStatus({ silent: true, force: true });
    }, 20000);
    setInterval(function () {
      if (document.visibilityState === "visible" && !state.busy) checkForUpdates(false);
    }, 30 * 60 * 1000);
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
