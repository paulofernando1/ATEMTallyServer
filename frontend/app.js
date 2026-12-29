"use strict";

const MODULES = [
  { name: "ATEM Tally Server", group: "Outputs", key: "server", chip: "ATEM Server" },
  { name: "ATEM Switcher (Input)", group: "Inputs", key: "atem", chip: "ATEM Switcher" },
  { name: "vMix Integration", group: "Inputs", key: "vmix", chip: "vMix" },
  { name: "OBS Integration", group: "Inputs", key: "obs", chip: "OBS" },
  { name: "Roland Switcher (Input)", group: "Inputs", key: "roland", chip: "Roland" },
  { name: "Hollyland / TSL UMD (Output)", group: "Outputs", key: "tsl", chip: "TSL" },
  { name: "OSC Universal Bridge (In/Out)", group: "Outputs", key: "osc", chip: "OSC" },
  { name: "USB Serial & Relays (Output)", group: "Outputs", key: "serial", chip: "Serial" }
];

const STATUS_CHIPS_ORDER = [
  { key: "server", label: "ATEM Server", target: "ATEM Tally Server" },
  { key: "web", label: "Web Tally", target: "ATEM Tally Server" },
  { key: "atem", label: "ATEM Switcher", target: "ATEM Switcher (Input)" },
  { key: "vmix", label: "vMix", target: "vMix Integration" },
  { key: "obs", label: "OBS", target: "OBS Integration" },
  { key: "roland", label: "Roland", target: "Roland Switcher (Input)" },
  { key: "tsl", label: "TSL", target: "Hollyland / TSL UMD (Output)" },
  { key: "osc", label: "OSC", target: "OSC Universal Bridge (In/Out)" },
  { key: "serial", label: "Serial", target: "USB Serial & Relays (Output)" },
  { key: "remotedisplay", label: "Remote I2C", target: "Remote Displays (I2C)" }
];

const state = {
  cfg: null,
  lanIP: "127.0.0.1",
  rows: [],
  statuses: {},
  clients: { hardware: [], repeaters: [], web: [], active_cam_ids: [] },
  filter: "All",
  selectedModule: "ATEM Tally Server",
  rowDomCache: [],
  layout: { leftColW: 365, bottomPanelH: 134, bottomSplitPct: 50 }
};

function goCall(method, ...args) {
  const api = window.go && window.go.main && window.go.main.App;
  if (!api || typeof api[method] !== "function") {
    return Promise.reject(new Error(`Wails binding unavailable: ${method}`));
  }
  return api[method](...args);
}

function showToast(msg, durationMs = 2600) {
  const el = document.getElementById("toast");
  el.textContent = msg;
  el.classList.remove("hidden");
  clearTimeout(showToast._timer);
  showToast._timer = setTimeout(() => el.classList.add("hidden"), durationMs);
}

// --- PROPRIETARY TITLEBAR ---
function winMinimize() { goCall("MinimizeWindow").catch(() => {}); }

function winToggleMax() {
  goCall("ToggleMaximizeWindow").then(syncMaxButton).catch(() => {});
}

function onTitlebarDblClick(e) {
  if (e.target.closest(".no-drag")) return;
  winToggleMax();
}

function syncMaxButton(isMax) {
  const btn = document.getElementById("btn-win-max");
  if (!btn) return;
  btn.innerHTML = isMax
    ? `<svg viewBox="0 0 12 12"><path d="M3.5 4h5v5h-5zM4.5 2.5h5v5" fill="none" stroke="currentColor" stroke-width="1.1"/></svg>`
    : `<svg viewBox="0 0 12 12"><rect x="2.5" y="2.5" width="7" height="7" fill="none" stroke="currentColor" stroke-width="1.1"/></svg>`;
}

function winClose() {
  goCall("RequestQuit").catch(() => window.close());
}

function copyLanIP() {
  navigator.clipboard?.writeText(state.lanIP).catch(() => {});
  showToast(`LAN IP copied: ${state.lanIP}`);
}

// --- INIT ---
async function bootstrap() {
  buildStatusChips();
  populateRemoteDisplayTargets();
  initSplitters();

  try {
    const init = await goCall("GetInitialState");
    state.cfg = init.config;
    state.lanIP = init.lan_ip || "127.0.0.1";
    state.rows = init.rows || [];
    state.clients = init.clients || state.clients;

    document.documentElement.dataset.platform = init.platform || "windows";
    if (init.version) {
      const vp = document.getElementById("version-pill");
      const av = document.getElementById("about-version");
      if (vp) vp.textContent = init.version;
      if (av) av.textContent = init.version;
    }

    document.getElementById("lan-ip-text").textContent = state.lanIP;
    applyThemeVisuals(state.cfg.theme_mode || "Dark");
    applyTouchMode(!!state.cfg.touch_mode);
    applyLayoutSizes(state.cfg.left_col_w, state.cfg.bottom_panel_h, state.cfg.bottom_split_pct);
    hydrateInputsFromConfig(state.cfg);
    applyStatuses(init.statuses || []);
    renderTallyRows(state.rows);
    renderClients(state.clients);
    setLeftFilter("All");
    updateRemoteDisplayVisibility();

    goCall("IsWindowMaximised").then(syncMaxButton).catch(() => {});
    refreshSerialPorts(true);

    if (init.imported_from_v1) {
      showToast("Config v1 automatically imported to v2 (backup saved)", 4200);
    }
  } catch (err) {
    showToast(`Init warning: ${err.message}`, 4000);
  }

  if (window.runtime && typeof window.runtime.EventsOn === "function") {
    window.runtime.EventsOn("tally:state", (rows) => {
      state.rows = rows || [];
      renderTallyRows(state.rows);
    });
    window.runtime.EventsOn("services:status", (statuses) => {
      applyStatuses(statuses || []);
    });
    window.runtime.EventsOn("clients:update", (snap) => {
      state.clients = snap || state.clients;
      renderClients(state.clients);
    });
  }
}

function hydrateInputsFromConfig(cfg) {
  document.getElementById("inp-server-port").value = cfg.server_port;
  document.getElementById("inp-web-port").value = cfg.web_port;
  document.getElementById("inp-atem-host").value = cfg.atem_host;
  document.getElementById("inp-vmix-host").value = cfg.vmix_host;
  document.getElementById("inp-vmix-port").value = cfg.vmix_port;
  document.getElementById("inp-obs-host").value = cfg.obs_host;
  document.getElementById("inp-obs-port").value = cfg.obs_port;
  document.getElementById("inp-obs-pass").value = cfg.obs_pass;
  document.getElementById("inp-obs-match").value = cfg.obs_match_type || "Auto";
  document.getElementById("inp-roland-host").value = cfg.roland_host;
  document.getElementById("inp-roland-port").value = cfg.roland_port;
  document.getElementById("inp-tsl-host").value = cfg.tsl_host;
  document.getElementById("inp-tsl-port").value = cfg.tsl_port;
  document.getElementById("inp-osc-host").value = cfg.osc_host;
  document.getElementById("inp-osc-port").value = cfg.osc_port;
  document.getElementById("inp-osc-listen").value = cfg.osc_listen;
  setSerialPortOptions([cfg.serial_port || "COM1"], cfg.serial_port);
  document.getElementById("inp-serial-proto").value = cfg.serial_proto || "Arduino";

  document.getElementById("rd-target").value = cfg.remotedisplay_target || "ALL";
  document.getElementById("rd-msg").value = cfg.remotedisplay_msg || "";
  setRemoteRadioValue(cfg.remotedisplay_mode_val || 0);
}

// --- STATUS CHIPS & MODULE SELECTOR ---
function buildStatusChips() {
  const container = document.getElementById("status-chips");
  container.innerHTML = "";
  for (const item of STATUS_CHIPS_ORDER) {
    const span = document.createElement("span");
    span.id = `chip-${item.key}`;
    span.className = "status-chip idle";
    span.textContent = `● ${item.label}`;
    span.onclick = () => selectLeftModule(item.target);
    container.appendChild(span);
  }
}

function setLeftFilter(cat) {
  state.filter = cat;
  document.querySelectorAll("#left-filter .seg-btn").forEach((btn) => {
    btn.classList.toggle("active", btn.dataset.filter === cat);
  });

  const options = MODULES.filter((m) => cat === "All" || m.group === cat);
  const sel = document.getElementById("server-selector");
  sel.innerHTML = "";
  for (const m of options) {
    const opt = document.createElement("option");
    opt.value = m.name;
    opt.textContent = m.name;
    sel.appendChild(opt);
  }
  if (!options.some((m) => m.name === state.selectedModule)) {
    state.selectedModule = options[0] ? options[0].name : "ATEM Tally Server";
  }
  sel.value = state.selectedModule;
  onSelectLeftModule(state.selectedModule);
}

function onSelectLeftModule(name) {
  state.selectedModule = name;
  document.querySelectorAll(".module-card").forEach((card) => {
    card.classList.toggle("hidden", card.dataset.module !== name);
  });
}

function selectLeftModule(name) {
  if (name === "Remote Displays (I2C)") {
    updateRemoteDisplayVisibility();
    return;
  }
  const mod = MODULES.find((m) => m.name === name);
  if (!mod) return;
  if (state.filter !== "All" && mod.group !== state.filter) {
    setLeftFilter("All");
  }
  state.selectedModule = name;
  document.getElementById("server-selector").value = name;
  onSelectLeftModule(name);
}

function updateRemoteDisplayVisibility() {
  const show = !!(state.cfg && state.cfg.remotedisplay_mode);
  document.getElementById("remotedisplay-section").classList.toggle("hidden", !show);
  const rdChip = document.getElementById("chip-remotedisplay");
  if (rdChip) rdChip.classList.toggle("hidden", !show);
}

function applyStatuses(list) {
  for (const st of list) {
    state.statuses[st.key] = st;
    const chip = document.getElementById(`chip-${st.key}`);
    if (chip) {
      chip.className = `status-chip ${st.color}`;
    }
    const badge = document.getElementById(`badge-${st.key}`);
    if (badge) {
      badge.className = `status-badge ${st.color}`;
      badge.textContent = st.label;
    }
  }

  // Sync button visual states
  setToggleBtn("btn-toggle-server", state.statuses.server?.color === "online", "Start Server", "Stop Server");
  const webOn = state.statuses.web?.color === "online";
  setToggleBtn("btn-toggle-web", webOn, "Start Web Tally", "Stop Web Tally");
  const webLbl = document.getElementById("lbl-web-status");
  if (webLbl && state.statuses.web) {
    webLbl.className = `web-status ${state.statuses.web.color}`;
    webLbl.textContent = state.statuses.web.color === "online"
      ? `● Web Tally: ${state.statuses.web.label.replace("● ", "")}`
      : state.statuses.web.label;
  }
  setToggleBtn("btn-toggle-atem", isActiveColor(state.statuses.atem?.color), "Connect ATEM", "Disconnect ATEM");
  setToggleBtn("btn-toggle-vmix", isActiveColor(state.statuses.vmix?.color), "Connect vMix", "Disconnect vMix");
  setToggleBtn("btn-toggle-obs", isActiveColor(state.statuses.obs?.color), "Connect OBS", "Disconnect OBS");
  setToggleBtn("btn-toggle-roland", isActiveColor(state.statuses.roland?.color), "Connect Roland", "Disconnect Roland");
  setToggleBtn("btn-toggle-tsl", state.statuses.tsl?.color === "online", "Enable TSL 3.1 (Hollyland)", "Disable TSL 3.1");
  setToggleBtn("btn-toggle-osc", state.statuses.osc?.color === "online", "Enable OSC Bridge", "Disable OSC");
  setToggleBtn("btn-toggle-serial", state.statuses.serial?.color === "online", "Enable USB Serial", "Disable USB Serial");

  const rdBadge = document.getElementById("rd-status-badge");
  if (rdBadge && state.statuses.remotedisplay) {
    rdBadge.className = `status-badge ${state.statuses.remotedisplay.color}`;
    rdBadge.textContent = state.statuses.remotedisplay.label;
  }
}

function isActiveColor(c) { return c === "online" || c === "connecting"; }

function setToggleBtn(id, active, offText, onText) {
  const btn = document.getElementById(id);
  if (!btn) return;
  btn.textContent = active ? onText : offText;
  btn.className = active ? "btn-danger full" : "btn-primary full";
}

// --- SERVICE TOGGLE ACTIONS ---
function syncEndpointsToGo() {
  return goCall(
    "UpdateEndpointFields",
    parseInt(document.getElementById("inp-server-port").value || "9910", 10),
    parseInt(document.getElementById("inp-web-port").value || "8080", 10),
    document.getElementById("inp-atem-host").value.trim(),
    document.getElementById("inp-vmix-host").value.trim(),
    parseInt(document.getElementById("inp-vmix-port").value || "8099", 10),
    document.getElementById("inp-obs-host").value.trim(),
    parseInt(document.getElementById("inp-obs-port").value || "4455", 10),
    document.getElementById("inp-obs-pass").value,
    document.getElementById("inp-obs-match").value,
    document.getElementById("inp-roland-host").value.trim(),
    parseInt(document.getElementById("inp-roland-port").value || "8023", 10),
    document.getElementById("inp-tsl-host").value.trim(),
    parseInt(document.getElementById("inp-tsl-port").value || "8900", 10),
    document.getElementById("inp-osc-host").value.trim(),
    parseInt(document.getElementById("inp-osc-port").value || "9000", 10),
    parseInt(document.getElementById("inp-osc-listen").value || "8000", 10),
    document.getElementById("inp-serial-port").value,
    document.getElementById("inp-serial-proto").value
  ).catch(() => {});
}

async function handleToggleResult(promise) {
  const errMsg = await promise;
  if (errMsg) showToast(errMsg, 3500);
}

function toggleServer() {
  const p = parseInt(document.getElementById("inp-server-port").value || "9910", 10);
  handleToggleResult(goCall("ToggleServer", p));
}
function toggleWebServer() {
  const p = parseInt(document.getElementById("inp-web-port").value || "8080", 10);
  handleToggleResult(goCall("ToggleWebServer", p));
}
function toggleAtem() {
  handleToggleResult(goCall("ToggleAtem", document.getElementById("inp-atem-host").value.trim()));
}
function toggleVmix() {
  handleToggleResult(goCall("ToggleVmix",
    document.getElementById("inp-vmix-host").value.trim(),
    parseInt(document.getElementById("inp-vmix-port").value || "8099", 10)
  ));
}
function toggleObs() {
  handleToggleResult(goCall("ToggleObs",
    document.getElementById("inp-obs-host").value.trim(),
    parseInt(document.getElementById("inp-obs-port").value || "4455", 10),
    document.getElementById("inp-obs-pass").value,
    document.getElementById("inp-obs-match").value
  ));
}
function onObsMatchChanged(val) { goCall("SetObsMatchType", val).catch(() => {}); }
function toggleRoland() {
  handleToggleResult(goCall("ToggleRoland",
    document.getElementById("inp-roland-host").value.trim(),
    parseInt(document.getElementById("inp-roland-port").value || "8023", 10)
  ));
}
function toggleTsl() {
  handleToggleResult(goCall("ToggleTsl",
    document.getElementById("inp-tsl-host").value.trim(),
    parseInt(document.getElementById("inp-tsl-port").value || "8900", 10)
  ));
}
function toggleOsc() {
  handleToggleResult(goCall("ToggleOsc",
    document.getElementById("inp-osc-host").value.trim(),
    parseInt(document.getElementById("inp-osc-port").value || "9000", 10),
    parseInt(document.getElementById("inp-osc-listen").value || "8000", 10)
  ));
}
function toggleSerial() {
  handleToggleResult(goCall("ToggleSerial",
    document.getElementById("inp-serial-port").value,
    document.getElementById("inp-serial-proto").value
  ));
}

async function refreshSerialPorts(silent = false) {
  try {
    const ports = await goCall("RefreshSerialPorts");
    const cur = document.getElementById("inp-serial-port").value || (state.cfg && state.cfg.serial_port);
    setSerialPortOptions(ports, cur);
    if (!silent) showToast(`Serial ports refreshed (${ports.length})`);
  } catch {}
}

function setSerialPortOptions(ports, selected) {
  const sel = document.getElementById("inp-serial-port");
  const list = (ports && ports.length) ? ports : ["No Ports Found"];
  sel.innerHTML = "";
  for (const p of list) {
    const opt = document.createElement("option");
    opt.value = p;
    opt.textContent = p;
    sel.appendChild(opt);
  }
  if (selected && list.includes(selected)) sel.value = selected;
  else sel.value = list[0];
}

// --- REMOTE DISPLAYS (I2C) ---
function populateRemoteDisplayTargets() {
  const sel = document.getElementById("rd-target");
  sel.innerHTML = `<option value="ALL">ALL</option>`;
  for (let i = 1; i <= 41; i++) {
    const opt = document.createElement("option");
    opt.value = `Cam ${i}`;
    opt.textContent = `Cam ${i}`;
    sel.appendChild(opt);
  }
}

function setRemoteRadioValue(val) {
  const r = document.querySelector(`input[name="rd_mode"][value="${val}"]`);
  if (r) r.checked = true;
  document.getElementById("btn-rd-send").disabled = (parseInt(val, 10) !== 6);
}

async function onRemoteDisplayTargetChanged(target) {
  try {
    const mode = await goCall("SetRemoteDisplayTarget", target);
    setRemoteRadioValue(mode);
  } catch {}
}

function sendRemoteDisplay() {
  const checked = document.querySelector(`input[name="rd_mode"]:checked`);
  const mode = checked ? parseInt(checked.value, 10) : 0;
  document.getElementById("btn-rd-send").disabled = (mode !== 6);
  const target = document.getElementById("rd-target").value;
  const msg = document.getElementById("rd-msg").value.trim();
  goCall("SendRemoteDisplayCommand", target, mode, msg).catch(() => {});
}

// --- SURGICAL TALLY TABLE RENDERING (60-120 FPS) ---
function createTallyRowElement(idx) {
  const row = document.createElement("div");
  row.className = "tally-row";
  row.innerHTML = `
    <div class="row-idx">${idx + 1}</div>
    <div><input type="text" class="row-scene-input" /></div>
    <div class="led1-group">
      <button class="led-btn" data-s="Off">Off</button>
      <button class="led-btn" data-s="Prog">Prog</button>
      <button class="led-btn" data-s="Prev">Prev</button>
      <button class="led-btn" data-s="ATT">ATT</button>
    </div>
    <div class="led2-group">
      <button class="rgb-btn" data-c="R">R</button>
      <button class="rgb-btn" data-c="G">G</button>
      <button class="rgb-btn" data-c="B">B</button>
    </div>
    <div class="row-orb idle">● Idle</div>
    <div><button class="row-del" title="Remove row">✕</button></div>
  `;

  const input = row.querySelector(".row-scene-input");
  input.addEventListener("input", () => goCall("SetSceneName", idx, input.value).catch(() => {}));

  row.querySelectorAll(".led-btn").forEach((btn) => {
    btn.addEventListener("click", () => goCall("SetLed1State", idx, btn.dataset.s).catch(() => {}));
  });
  row.querySelectorAll(".rgb-btn").forEach((btn) => {
    btn.addEventListener("click", () => goCall("ToggleLed2Color", idx, btn.dataset.c).catch(() => {}));
  });
  row.querySelector(".row-del").addEventListener("click", () => {
    goCall("RemoveTallyRow", idx).then((rows) => {
      state.rows = rows || [];
      renderTallyRows(state.rows);
    }).catch(() => {});
  });

  return {
    el: row,
    input,
    ledBtns: Array.from(row.querySelectorAll(".led-btn")),
    rgbBtns: Array.from(row.querySelectorAll(".rgb-btn")),
    orb: row.querySelector(".row-orb")
  };
}

function renderTallyRows(rows) {
  const container = document.getElementById("tally-rows-scroll");
  while (state.rowDomCache.length < rows.length) {
    const idx = state.rowDomCache.length;
    const item = createTallyRowElement(idx);
    state.rowDomCache.push(item);
    container.appendChild(item.el);
  }
  while (state.rowDomCache.length > rows.length) {
    const removed = state.rowDomCache.pop();
    removed.el.remove();
  }

  for (let i = 0; i < rows.length; i++) {
    const r = rows[i];
    const dom = state.rowDomCache[i];

    if (document.activeElement !== dom.input && dom.input.value !== r.scene) {
      dom.input.value = r.scene;
    }

    dom.el.className = "tally-row" + (
      r.led1 === "Prog" ? " state-prog" :
      r.led1 === "Prev" ? " state-prev" :
      r.led1 === "ATT" ? " state-att" : ""
    );

    for (const b of dom.ledBtns) {
      const s = b.dataset.s;
      const on = r.led1 === s;
      b.className = "led-btn" + (on ? ` active-${s.toLowerCase()}` : "");
    }

    dom.rgbBtns[0].className = "rgb-btn" + (r.led2_r ? " active-r" : "");
    dom.rgbBtns[1].className = "rgb-btn" + (r.led2_g ? " active-g" : "");
    dom.rgbBtns[2].className = "rgb-btn" + (r.led2_b ? " active-b" : "");

    const base = r.online ? "● Online" : "● Idle";
    if (r.led1 === "Prog") {
      dom.orb.textContent = `${base} [PGM]`;
      dom.orb.style.color = "#dc2626";
    } else if (r.led1 === "Prev") {
      dom.orb.textContent = `${base} [PVW]`;
      dom.orb.style.color = "#16a34a";
    } else if (r.led1 === "ATT") {
      dom.orb.textContent = `${base} [ATT]`;
      dom.orb.style.color = "#2563eb";
    } else if (r.online) {
      dom.orb.textContent = "● Online";
      dom.orb.style.color = "#10b981";
    } else {
      dom.orb.textContent = "● Idle";
      dom.orb.style.color = "var(--subtext)";
    }
  }

  const addBtn = document.getElementById("btn-add-row");
  if (rows.length >= 41) {
    addBtn.disabled = true;
    addBtn.textContent = "Max Rows Reached";
  } else {
    addBtn.disabled = false;
    addBtn.textContent = "➕ Add Tally Light Row";
  }
}

function addTallyRow() {
  goCall("AddTallyRow").then((rows) => {
    state.rows = rows || [];
    renderTallyRows(state.rows);
  }).catch(() => {});
}

function clearAllTallies() {
  goCall("ClearAllTallies").then((rows) => {
    state.rows = rows || [];
    renderTallyRows(state.rows);
  }).catch(() => {});
}

// --- CLIENTS DISPLAY ---
function renderClients(snap) {
  const webList = document.getElementById("web-clients-list");
  const webClients = snap.web || [];
  document.getElementById("web-clients-count").textContent = String(webClients.length);

  if (webClients.length === 0) {
    webList.innerHTML = `<div class="empty-hint">No Web Clients Connected</div>`;
  } else {
    webList.innerHTML = "";
    for (const wc of webClients) {
      const row = document.createElement("div");
      row.className = "web-client-row";
      const lbl = document.createElement("span");
      lbl.textContent = `🌐 Tally SID: ${wc.sid}`;
      const sel = document.createElement("select");
      sel.className = "compact-select";
      for (let i = 0; i < 41; i++) {
        const opt = document.createElement("option");
        opt.value = String(i);
        opt.textContent = `Cam ${i + 1}`;
        sel.appendChild(opt);
      }
      sel.value = String(wc.cam_idx);
      sel.onchange = () => goCall("SetWebClientCam", wc.sid, parseInt(sel.value, 10)).catch(() => {});
      row.appendChild(lbl);
      row.appendChild(sel);
      webList.appendChild(row);
    }
  }

  const lines = [];
  for (const wc of webClients) {
    lines.push(`🌐 Web Tally: Cam ${wc.cam_idx + 1} (SID: ${wc.sid})`);
  }
  for (const hc of (snap.hardware || [])) {
    const s = hc.is_initialized ? "Active" : "Sync";
    const camStr = hc.tally_id >= 0 ? String(hc.tally_id + 1) : "?";
    lines.push(`🚨 Tally [${hc.ip}]: Cam ${camStr} (${s})`);
  }
  for (const rep of (snap.repeaters || [])) {
    const roleStr = rep.role >= 0 ? `SubTally: Cam ${rep.role + 1}` : "Role: ?";
    lines.push(`  └─ [${rep.ip}] ${roleStr} via Repeater (${rep.parent_ip})`);
  }

  const srvUp = state.statuses.server?.color === "online";
  const webUp = state.statuses.web?.color === "online";
  const box = document.getElementById("active-clients-box");
  if (lines.length === 0) {
    box.textContent = (srvUp || webUp) ? "No active clients detected." : "Waiting for connections...";
  } else {
    box.textContent = lines.join("\n");
  }
}

// --- THEME & MODALS ---
function applyThemeVisuals(mode) {
  let effective = mode;
  if (mode === "System") {
    effective = window.matchMedia("(prefers-color-scheme: light)").matches ? "Light" : "Dark";
  }
  document.documentElement.setAttribute("data-theme", effective);
  const btn = document.getElementById("btn-theme-toggle");
  if (btn) btn.textContent = effective === "Dark" ? "☀️ Light" : "🌙 Dark";
}

function toggleThemeMode() {
  const cur = document.documentElement.getAttribute("data-theme") || "Dark";
  const next = cur === "Dark" ? "Light" : "Dark";
  if (state.cfg) state.cfg.theme_mode = next;
  applyThemeVisuals(next);
  document.getElementById("pref-theme").value = next;
  goCall("SetThemeMode", next).catch(() => {});
}

function applyTouchMode(enabled) {
  document.body.classList.toggle("touch-scale", !!enabled);
}

function openSettingsModal() {
  if (state.cfg) {
    document.getElementById("pref-save-exit").checked = !!state.cfg.save_on_exit;
    document.getElementById("pref-save-win").checked = !!state.cfg.save_window;
    document.getElementById("pref-rd-mode").checked = !!state.cfg.remotedisplay_mode;
    document.getElementById("pref-touch-mode").checked = !!state.cfg.touch_mode;
    document.getElementById("pref-auto-server").checked = !!state.cfg.auto_server;
    document.getElementById("pref-auto-web").checked = !!state.cfg.auto_web_tally;
    document.getElementById("pref-auto-obs").checked = !!state.cfg.auto_obs;
    document.getElementById("pref-auto-vmix").checked = !!state.cfg.auto_vmix;
    document.getElementById("pref-auto-atem").checked = !!state.cfg.auto_atem;
    document.getElementById("pref-auto-roland").checked = !!state.cfg.auto_roland;
    document.getElementById("pref-auto-tsl").checked = !!state.cfg.auto_tsl;
    document.getElementById("pref-auto-osc").checked = !!state.cfg.auto_osc;
    document.getElementById("pref-auto-serial").checked = !!state.cfg.auto_serial;
    document.getElementById("pref-theme").value = state.cfg.theme_mode || "Dark";
  }

  // Populate connected Tally IPs
  const ips = [];
  for (const hc of (state.clients.hardware || [])) {
    if (hc.is_connected && !ips.includes(hc.ip)) ips.push(hc.ip);
  }
  for (const rep of (state.clients.repeaters || [])) {
    if (!ips.includes(rep.ip)) ips.push(rep.ip);
  }
  const sel = document.getElementById("mgmt-tally-select");
  sel.innerHTML = "";
  const list = ips.length ? ips : ["No Tally Connected"];
  for (const ip of list) {
    const opt = document.createElement("option");
    opt.value = ip;
    opt.textContent = ip;
    sel.appendChild(opt);
  }
  document.getElementById("mgmt-tally-info").textContent = "Select a Tally Light\nto view details";
  document.getElementById("btn-ota-update").disabled = true;

  document.getElementById("modal-settings").classList.remove("hidden");
}

function savePreferences() {
  const patch = {
    save_on_exit: document.getElementById("pref-save-exit").checked,
    save_window: document.getElementById("pref-save-win").checked,
    remotedisplay_mode: document.getElementById("pref-rd-mode").checked,
    touch_mode: document.getElementById("pref-touch-mode").checked,
    auto_server: document.getElementById("pref-auto-server").checked,
    auto_web_tally: document.getElementById("pref-auto-web").checked,
    auto_obs: document.getElementById("pref-auto-obs").checked,
    auto_vmix: document.getElementById("pref-auto-vmix").checked,
    auto_atem: document.getElementById("pref-auto-atem").checked,
    auto_roland: document.getElementById("pref-auto-roland").checked,
    auto_tsl: document.getElementById("pref-auto-tsl").checked,
    auto_osc: document.getElementById("pref-auto-osc").checked,
    auto_serial: document.getElementById("pref-auto-serial").checked,
    theme_mode: document.getElementById("pref-theme").value
  };
  applyThemeVisuals(patch.theme_mode);
  applyTouchMode(patch.touch_mode);
  goCall("UpdatePreferences", patch).then((updated) => {
    state.cfg = updated;
    updateRemoteDisplayVisibility();
  }).catch(() => {});
}

async function fetchTallyDiagnostics() {
  const ip = document.getElementById("mgmt-tally-select").value;
  if (!ip || ip === "No Tally Connected") return;
  const infoBox = document.getElementById("mgmt-tally-info");
  const otaBtn = document.getElementById("btn-ota-update");
  infoBox.textContent = "Fetching detailed diagnostics...";
  otaBtn.disabled = true;

  try {
    const res = await goCall("FetchTallyDiagnostics", ip);
    if (res.success) {
      infoBox.textContent =
        `Device Name: ${res.device_name}\n` +
        `IP: ${res.ip}\n` +
        `Subnet Mask: ${res.subnet_mask}\n` +
        `Gateway: ${res.gateway}\n` +
        `Signal: ${res.signal}\n` +
        `Battery Voltage: ${res.battery_voltage}\n` +
        `Static IP: ${res.static_ip}\n` +
        `Firmware Version: ${res.firmware_version}\n` +
        `Status: ${res.status}`;
      otaBtn.disabled = false;
    } else {
      infoBox.textContent = `Connection Error:\n${res.error || "Tally Offline"}`;
    }
  } catch (err) {
    infoBox.textContent = `Error: ${err.message}`;
  }
}

function openOtaUpdate() {
  const ip = document.getElementById("mgmt-tally-select").value;
  if (ip && ip !== "No Tally Connected") {
    openUrl(`http://${ip}/update`);
  }
}

async function openQRModal() {
  try {
    const res = await goCall("GenerateWebQR");
    document.getElementById("qr-url").textContent = res.url;
    document.getElementById("qr-img").src = res.data_uri || "";
    document.getElementById("qr-warn").classList.toggle("hidden", !!res.is_web_running);
    document.getElementById("modal-qr").classList.remove("hidden");
  } catch (err) {
    showToast(`QR Error: ${err.message}`);
  }
}

function copyQrUrl() {
  const url = document.getElementById("qr-url").textContent;
  navigator.clipboard?.writeText(url).catch(() => {});
  showToast(`Copied: ${url}`);
}

function openHelpModal() {
  document.getElementById("modal-help").classList.remove("hidden");
}

function closeModal(id) {
  document.getElementById(id).classList.add("hidden");
}

function closeModalOnBackdrop(e, id) {
  if (e.target.id === id) closeModal(id);
}

function openUrl(url) {
  goCall("OpenExternalURL", url).catch(() => {});
}

document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") {
    ["modal-qr", "modal-settings", "modal-help"].forEach(closeModal);
  }
});

// Keep endpoint inputs synced before leaving
document.addEventListener("change", (e) => {
  if (e.target.closest("#module-cards-slot")) syncEndpointsToGo();
});

// --- RESIZABLE SPLITTERS ---
function clampVal(v, min, max) {
  return Math.max(min, Math.min(max, v));
}

function applyLayoutSizes(leftColW, bottomPanelH, bottomSplitPct) {
  const lw = Math.round(clampVal(Number(leftColW) || 365, 260, 580));
  const bh = Math.round(clampVal(Number(bottomPanelH) || 134, 92, 420));
  const bp = Number(clampVal(Number(bottomSplitPct) || 50, 22, 78).toFixed(2));
  state.layout = { leftColW: lw, bottomPanelH: bh, bottomSplitPct: bp };
  const rootStyle = document.documentElement.style;
  rootStyle.setProperty("--left-col-w", `${lw}px`);
  rootStyle.setProperty("--bottom-panel-h", `${bh}px`);
  rootStyle.setProperty("--bottom-split-pct", `${bp}%`);
}

function persistLayoutSizes() {
  const { leftColW, bottomPanelH, bottomSplitPct } = state.layout;
  goCall("SaveLayoutSizes", leftColW, bottomPanelH, bottomSplitPct).catch(() => {});
}

function getEffectiveZoom() {
  if (document.documentElement.dataset.platform === "linux") return 1.0;
  return document.body.classList.contains("touch-scale") ? 1.15 : 1.0;
}

function initSplitters() {
  const splitMain = document.getElementById("split-main-v");
  const splitRight = document.getElementById("split-right-h");
  const splitBottom = document.getElementById("split-bottom-v");
  const workspace = document.querySelector(".workspace");
  const rightCol = document.querySelector(".right-col");
  const bottomCards = document.querySelector(".bottom-cards");

  const bindDrag = (el, axis, onMove, onReset) => {
    if (!el) return;
    let activeId = null;

    el.addEventListener("pointerdown", (e) => {
      if (e.button !== 0) return;
      activeId = e.pointerId;
      el.setPointerCapture(activeId);
      el.classList.add("dragging");
      document.body.classList.add(axis === "x" ? "resizing-v" : "resizing-h");
      e.preventDefault();
    });

    el.addEventListener("pointermove", (e) => {
      if (activeId !== e.pointerId) return;
      onMove(e);
    });

    const endDrag = (e) => {
      if (activeId !== e.pointerId) return;
      try { el.releasePointerCapture(activeId); } catch {}
      activeId = null;
      el.classList.remove("dragging");
      document.body.classList.remove("resizing-v", "resizing-h");
      persistLayoutSizes();
    };

    el.addEventListener("pointerup", endDrag);
    el.addEventListener("pointercancel", endDrag);
    el.addEventListener("dblclick", () => {
      onReset();
      persistLayoutSizes();
    });
  };

  bindDrag(
    splitMain,
    "x",
    (e) => {
      const z = getEffectiveZoom();
      const rect = workspace.getBoundingClientRect();
      const maxW = Math.min(580, Math.max(260, rect.width - 460));
      const newW = clampVal((e.clientX / z) - rect.left - 18, 260, maxW);
      applyLayoutSizes(newW, state.layout.bottomPanelH, state.layout.bottomSplitPct);
    },
    () => applyLayoutSizes(365, state.layout.bottomPanelH, state.layout.bottomSplitPct)
  );

  bindDrag(
    splitRight,
    "y",
    (e) => {
      const z = getEffectiveZoom();
      const rect = rightCol.getBoundingClientRect();
      const maxH = Math.min(420, Math.max(92, rect.height - 190));
      const newH = clampVal(rect.bottom - (e.clientY / z) - 14, 92, maxH);
      applyLayoutSizes(state.layout.leftColW, newH, state.layout.bottomSplitPct);
    },
    () => applyLayoutSizes(state.layout.leftColW, 134, state.layout.bottomSplitPct)
  );

  bindDrag(
    splitBottom,
    "x",
    (e) => {
      const z = getEffectiveZoom();
      const rect = bottomCards.getBoundingClientRect();
      if (rect.width <= 0) return;
      const pct = clampVal((((e.clientX / z) - rect.left) / rect.width) * 100, 22, 78);
      applyLayoutSizes(state.layout.leftColW, state.layout.bottomPanelH, pct);
    },
    () => applyLayoutSizes(state.layout.leftColW, state.layout.bottomPanelH, 50)
  );
}

window.addEventListener("DOMContentLoaded", bootstrap);
