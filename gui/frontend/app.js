// Multi ISP Proxy - Wails v2 frontend
// Calls Go backend methods via window.go.main.App (lowercase 'main' = Go package name)

// Helper to safely get the backend App object
function getBackendApp() {
  // Wails injects Go methods under window.go.<package>.<struct>
  // Package is "main" (lowercase), struct is "App"
  if (window.go && window.go.main && window.go.main.App) {
    return window.go.main.App;
  }
  return null;
}

// Wails v2 exposes event APIs as flat functions on window.runtime:
//   window.runtime.EventsOn(name, cb)
//   window.runtime.EventsOff(name, ...)
//   window.runtime.EventsEmit(name, ...)
function onEvent(name, callback) {
  return window.runtime.EventsOn(name, callback);
}
function offEvent(name) {
  return window.runtime.EventsOff(name);
}

// Global error handler - catches any JS error early
window.onerror = function(msg, url, line, col, err) {
  const detail = "ERROR: " + msg + " at line " + line + " col " + col;
  console.log("[gui-js] " + detail);
  const app = getBackendApp();
  if (app && app.LogFrontend) { try { app.LogFrontend(detail); } catch(e) {} }
  return false;
};
window.addEventListener('unhandledrejection', function(e) {
  const detail = "UNHANDLED REJECTION: " + (e.reason && e.reason.message ? e.reason.message : String(e.reason));
  console.log("[gui-js] " + detail);
  const app = getBackendApp();
  if (app && app.LogFrontend) { try { app.LogFrontend(detail); } catch(e2) {} }
});

let App;
try {
  App = getBackendApp();
  if (!App) throw new Error("window.go.main.App is undefined — Wails bindings not injected yet");
  if (typeof window.runtime.EventsOn !== "function") throw new Error("window.runtime.EventsOn is not a function");
  App.LogFrontend("app.js loaded successfully, App and EventsOn are available");
} catch (e) {
  const detail = "FAILED to initialize: " + e.message;
  console.log("[gui-js] " + detail);
  const app = getBackendApp();
  if (app && app.LogFrontend) { try { app.LogFrontend(detail); } catch(e2) {} }
  const list = document.getElementById("iface-list");
  if (list) list.innerHTML = '<div class="loading" style="color:var(--danger);">初始化失败: ' + e.message + '</div>';
  document.title = "INIT FAILED";
}

// ---------- State ----------
let allInterfaces = [];
let selectedIfaces = new Set();
let running = false;
let refreshTimer = null;
let savedConfig = null; // loaded from backend
let savedSelectionsApplied = false;
let loadingInterfaces = false;

// ---------- DOM helpers ----------
const $ = (sel) => document.querySelector(sel);

function resetActionButtons() {
  const btnStart = $("#btn-start");
  if (btnStart) {
    btnStart.disabled = false;
    btnStart.textContent = "启动代理";
  }
  const btnStop = $("#btn-stop");
  if (btnStop) {
    btnStop.disabled = false;
    btnStop.textContent = "停止代理";
  }
}

function setView(name) {
  $("#view-setup").style.display = name === "setup" ? "block" : "none";
  $("#view-running").style.display = name === "running" ? "block" : "none";
  if (name === "setup") {
    resetActionButtons();
  }
}

function setBadge(text, cls) {
  const badge = $("#status-badge");
  badge.textContent = text;
  badge.className = "badge " + cls;
}

function setFooter(text) {
  $("#footer-info").textContent = text;
}

function showError(msg) {
  const box = $("#setup-error");
  if (msg) {
    box.textContent = msg;
    box.style.display = "block";
  } else {
    box.style.display = "none";
  }
}

function formatBytes(b) {
  if (b < 1024) return b + " B";
  const units = ["KB", "MB", "GB", "TB"];
  let i = -1;
  do {
    b /= 1024;
    i++;
  } while (b >= 1024 && i < units.length - 1);
  return b.toFixed(1) + " " + units[i];
}

// ---------- Interface list ----------
async function loadInterfaces(retries = 0) {
  if (loadingInterfaces && retries === 0) {
    return;
  }
  loadingInterfaces = true;

  const list = $("#iface-list");
  // Capture currently selected interface names so refreshes preserve user choices
  const previousSelectedNames = new Set();
  allInterfaces.forEach((iface, i) => {
    if (selectedIfaces.has(i)) {
      previousSelectedNames.add(iface.friendlyName || iface.name);
    }
  });

  if (allInterfaces.length === 0) {
    list.innerHTML = '<div class="loading">加载接口中...</div>';
  }

  try {
    console.log("[gui-js] loadInterfaces called, retries=" + retries);
    App.LogFrontend("loadInterfaces called, retries=" + retries);
    allInterfaces = await App.ListInterfaces();
    const desc = allInterfaces ? ("length=" + allInterfaces.length + ", type=" + typeof allInterfaces + ", isArray=" + Array.isArray(allInterfaces)) : ("value=" + String(allInterfaces) + ", type=" + typeof allInterfaces);
    console.log("[gui-js] ListInterfaces returned:", desc);
    App.LogFrontend("ListInterfaces returned: " + desc);
    if (!allInterfaces || allInterfaces.length === 0) {
      // Backend may still be discovering; retry a few times before giving up
      if (retries < 10) {
        list.innerHTML = `<div class="loading">正在加载网络接口，请稍候... (${retries + 1}/10)</div>`;
        loadingInterfaces = false;
        setTimeout(() => loadInterfaces(retries + 1), 1500);
        return;
      }
      list.innerHTML = '<div class="loading" style="color:var(--warning);">加载超时，请刷新接口</div>';
      return;
    }

    if (!savedSelectionsApplied && savedConfig && savedConfig.selectedIfaces && savedConfig.selectedIfaces.length > 0) {
      applySavedInterfaceSelections();
      savedSelectionsApplied = true;
    } else if (previousSelectedNames.size > 0) {
      selectedIfaces.clear();
      allInterfaces.forEach((iface, i) => {
        if (previousSelectedNames.has(iface.friendlyName || iface.name)) {
          selectedIfaces.add(i);
        }
      });
    }
    renderInterfaceList();
    updateIfaceCount();
  } catch (err) {
    console.log("[gui-js] loadInterfaces error:", err);
    App.LogFrontend("loadInterfaces error: " + err);
    list.innerHTML = `<div class="loading" style="color:var(--danger);">获取接口失败: ${err}</div>`;
  } finally {
    loadingInterfaces = false;
  }
}

function renderInterfaceList() {
  const list = $("#iface-list");
  if (allInterfaces.length === 0) {
    list.innerHTML = '<div class="loading">未找到可用接口</div>';
    return;
  }
  list.innerHTML = "";
  allInterfaces.forEach((iface, i) => {
    const item = document.createElement("div");
    item.className = "iface-item" + (selectedIfaces.has(i) ? " selected" : "");
    item.onclick = () => toggleIface(i);

    const dot = document.createElement("span");
    dot.className = "dot " + (iface.alive ? "dot-up" : "dot-down");

    const name = document.createElement("span");
    name.className = "name";
    name.textContent = iface.friendlyName || iface.name;

    const ip = document.createElement("span");
    ip.className = "ip";
    ip.textContent = iface.ip;

    const gw = document.createElement("span");
    gw.className = "gw";
    gw.textContent = iface.gateway ? "GW:" + iface.gateway : "";

    item.append(dot, name, ip, gw);
    list.appendChild(item);
  });
}

function toggleIface(i) {
  if (selectedIfaces.has(i)) {
    selectedIfaces.delete(i);
  } else {
    selectedIfaces.add(i);
  }
  const items = $("#iface-list").querySelectorAll(".iface-item");
  if (items[i]) {
    items[i].classList.toggle("selected");
  }
  updateIfaceCount();
}

function updateIfaceCount() {
  $("#iface-count").textContent = "已选 " + selectedIfaces.size + " 个";
}

// ---------- Start / Stop ----------
async function startProxy() {
  showError(null);
  const addr = $("#proxy-addr").value.trim();
  const autoProxy = $("#auto-sys-proxy").checked;
  let mode = "round-robin";
  if (document.querySelector('input[name="mode"]:checked').value === "failover") {
    mode = "failover";
  }

  const indices = Array.from(selectedIfaces);
  if (indices.length === 0) {
    showError("请至少选择一个网络接口");
    return;
  }

  const btnStart = $("#btn-start");
  btnStart.disabled = true;
  btnStart.innerHTML = '<span class="spinner"></span>正在启动...';
  setFooter("正在启动代理...");

  try {
    await App.StartProxy({
      addr: addr,
      mode: mode,
      interfaceIndices: indices,
      autoSystemProxy: autoProxy,
    });
    running = true;
    setBadge("运行中", "badge-on");
    setView("running");
    setFooter("代理已启动");
    startRefresh();
    await refreshRunning();
  } catch (err) {
    showError(String(err));
    setFooter("启动失败");
  } finally {
    btnStart.disabled = false;
    btnStart.textContent = "启动代理";
  }
}

async function stopProxy() {
  const btn = $("#btn-stop");
  btn.disabled = true;
  // Show a spinner + status text so the user knows the system is waiting
  // for active connections to drain.
  btn.innerHTML = '<span class="spinner"></span>正在停止...';
  setFooter("正在停止代理，等待活跃连接关闭...");
  stopRefresh();
  try {
    await App.StopProxy();
    running = false;
    setBadge("未运行", "badge-off");
    setView("setup");
    setFooter("代理已停止");
    await loadInterfaces();
  } catch (err) {
    // If the proxy was already stopped (e.g. from tray), just refresh
    // the UI silently instead of showing an error.
    const msg = String(err);
    if (msg.includes("代理未在运行")) {
      running = false;
      setBadge("未运行", "badge-off");
      setView("setup");
      setFooter("代理已停止");
      await loadInterfaces();
    } else {
      setFooter("停止时出错: " + msg);
    }
  } finally {
    btn.disabled = false;
    btn.innerHTML = "停止代理";
  }
}

async function resetStats() {
  try {
    await App.ResetStats();
    setFooter("统计已重置");
  } catch (err) {
    setFooter("重置失败: " + err);
  }
}

// ---------- Running view refresh ----------
function startRefresh() {
  stopRefresh();
  refreshTimer = setInterval(refreshRunning, 2000);
}

function stopRefresh() {
  if (refreshTimer) {
    clearInterval(refreshTimer);
    refreshTimer = null;
  }
}

async function refreshRunning() {
  try {
    const data = await App.GetRunningStatus();
    if (!data) return;

    $("#http-addr").textContent = data.httpAddr || "-";
    $("#socks5-addr").textContent = data.socks5Addr || "不可用";
    $("#mode-label").textContent = data.modeLabel || "-";
    $("#sysproxy-label").textContent = data.systemProxy ? "已启用" : "未启用";
    $("#sysproxy-label").style.color = data.systemProxy ? "var(--success)" : "var(--text-muted)";

    // Interface stats
    const tbody = $("#iface-stats");
    tbody.innerHTML = "";
    (data.interfaces || []).forEach((iface) => {
      const tr = document.createElement("tr");
      const dot = iface.alive
        ? '<span class="status-dot" style="background:var(--success);"></span>'
        : '<span class="status-dot" style="background:var(--danger);"></span>';
      tr.innerHTML = `
        <td>${dot}${iface.alive ? "UP" : "DOWN"}</td>
        <td style="font-family:'Segoe UI',sans-serif;">${iface.name}</td>
        <td>${iface.ip}</td>
        <td>${formatBytes(iface.bytesSent)}</td>
        <td>${formatBytes(iface.bytesRecv)}</td>
      `;
      tbody.appendChild(tr);
    });

    // Connection stats
    $("#active-conns").textContent = data.activeConnections;
    $("#total-conns").textContent = data.totalConnections;
  } catch (err) {
    // ignore refresh errors
  }
}

// ---------- Save / Load settings ----------
function showSaveStatus(msg, isError) {
  const el = $("#save-status");
  el.textContent = msg;
  el.className = "save-status " + (isError ? "error" : "success");
  el.style.display = "block";
  setTimeout(() => { el.style.display = "none"; }, 3000);
}

async function saveSettings() {
  const addr = $("#proxy-addr").value.trim();
  const mode = document.querySelector('input[name="mode"]:checked').value;
  const autoProxy = $("#auto-sys-proxy").checked;

  // Collect selected interface names (stable identifiers)
  const names = [];
  allInterfaces.forEach((iface, i) => {
    if (selectedIfaces.has(i)) {
      names.push(iface.friendlyName || iface.name);
    }
  });

  try {
    await App.SaveConfig(addr, mode, autoProxy, names);
    showSaveStatus("设置已保存 ✓", false);
  } catch (err) {
    showSaveStatus("保存失败: " + err, true);
  }
}

async function loadSavedSettings() {
  try {
    savedConfig = await App.LoadConfig();
    if (!savedConfig) {
      App.LogFrontend("No saved config found, using defaults");
      return;
    }
    App.LogFrontend("Loaded config: addr=" + savedConfig.addr +
      " mode=" + savedConfig.mode +
      " autoProxy=" + savedConfig.autoSystemProxy +
      " ifaces=" + JSON.stringify(savedConfig.selectedIfaces));

    // Populate form fields
    if (savedConfig.addr) $("#proxy-addr").value = savedConfig.addr;
    if (savedConfig.mode === "failover" || savedConfig.mode === "round-robin") {
      const radio = document.querySelector('input[name="mode"][value="' + savedConfig.mode + '"]');
      if (radio) radio.checked = true;
    }
    if (savedConfig.autoSystemProxy !== undefined) {
      $("#auto-sys-proxy").checked = savedConfig.autoSystemProxy;
    }
  } catch (err) {
    App.LogFrontend("LoadConfig error: " + err);
  }
}

// After interfaces are discovered, apply saved interface selections by name match.
function applySavedInterfaceSelections() {
  if (!savedConfig || !savedConfig.selectedIfaces || savedConfig.selectedIfaces.length === 0) {
    return;
  }
  selectedIfaces.clear();
  savedConfig.selectedIfaces.forEach((name) => {
    allInterfaces.forEach((iface, i) => {
      const label = iface.friendlyName || iface.name;
      if (label === name) {
        selectedIfaces.add(i);
      }
    });
  });
  renderInterfaceList();
  updateIfaceCount();
}

// ---------- Event wiring ----------
document.addEventListener("DOMContentLoaded", async () => {
  $("#btn-start").onclick = startProxy;
  $("#btn-stop").onclick = stopProxy;
  $("#btn-save").onclick = saveSettings;
  $("#btn-refresh").onclick = () => loadInterfaces();
  $("#btn-select-all").onclick = () => {
    allInterfaces.forEach((_, i) => selectedIfaces.add(i));
    renderInterfaceList();
    updateIfaceCount();
  };
  $("#btn-select-none").onclick = () => {
    selectedIfaces.clear();
    renderInterfaceList();
    updateIfaceCount();
  };
  $("#btn-reset-stats").onclick = resetStats;

  // Listen for fatal errors from Go backend
  onEvent("app:fatal", (msg) => {
    App.LogFrontend("app:fatal event received: " + msg);
    showError(msg);
    setBadge("错误", "badge-error");
    setFooter("启动失败");
  });

  // Listen for interfaces ready (backend discovers async)
  onEvent("app:ifaces-ready", () => {
    console.log("[gui-js] app:ifaces-ready event received");
    App.LogFrontend("app:ifaces-ready event received");
    loadInterfaces();
  });

  // Listen for proxy stopped from tray — switch back to setup view
  onEvent("app:proxy-stopped", () => {
    console.log("[gui-js] app:proxy-stopped event received");
    App.LogFrontend("app:proxy-stopped event received");
    running = false;
    stopRefresh();
    setBadge("未运行", "badge-off");
    setView("setup");
    setFooter("代理已停止");
    loadInterfaces();
  });

  // Listen for unexpected proxy runtime errors — return to setup view and show error
  onEvent("app:proxy-error", (msg) => {
    console.log("[gui-js] app:proxy-error event received: " + msg);
    App.LogFrontend("app:proxy-error event received: " + msg);
    running = false;
    stopRefresh();
    setBadge("错误", "badge-error");
    setView("setup");
    showError("代理异常退出: " + msg);
    setFooter("代理异常退出");
    loadInterfaces();
  });

  // 1. Load saved settings (populates form fields + stores selected names)
  await loadSavedSettings();

  // 2. Load interfaces (applies saved selections internally via applySavedInterfaceSelections)
  console.log("[gui-js] DOMContentLoaded, calling initial loadInterfaces");
  App.LogFrontend("DOMContentLoaded, calling initial loadInterfaces");
  await loadInterfaces();
});
