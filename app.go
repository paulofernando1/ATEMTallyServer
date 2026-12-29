package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"atemtallyserver/internal/config"
	"atemtallyserver/internal/protocols"
	"atemtallyserver/internal/webserver"
	"atemtallyserver/internal/winutil"

	qrcode "github.com/skip2/go-qrcode"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const appWindowClassName = "TallyServerProV2Window"

// AppVersion can be overridden at build time via -ldflags "-X main.AppVersion=v2.x.y".
var AppVersion = "v2.0.0"

type TallyRowState struct {
	Index  int    `json:"index"`
	Scene  string `json:"scene"`
	Led1   string `json:"led1"` // "Off" | "Prog" | "Prev" | "ATT"
	Led2R  bool   `json:"led2_r"`
	Led2G  bool   `json:"led2_g"`
	Led2B  bool   `json:"led2_b"`
	Online bool   `json:"online"`
}

type ModuleStatus struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Color string `json:"color"` // "idle" | "connecting" | "online" | "error"
}

type ClientsSnapshot struct {
	Hardware     []protocols.HardwareClientInfo `json:"hardware"`
	Repeaters    []protocols.RepeaterSubClient  `json:"repeaters"`
	Web          []protocols.WebClientInfo      `json:"web"`
	ActiveCamIDs []int                          `json:"active_cam_ids"`
}

type InitialState struct {
	Config         config.ConfigV2 `json:"config"`
	ImportedFromV1 bool            `json:"imported_from_v1"`
	LanIP          string          `json:"lan_ip"`
	Rows           []TallyRowState `json:"rows"`
	Statuses       []ModuleStatus  `json:"statuses"`
	Clients        ClientsSnapshot `json:"clients"`
	SerialPorts    []string        `json:"serial_ports"`
	Version        string          `json:"version"`
	Platform       string          `json:"platform"`
}

type QRResult struct {
	URL          string `json:"url"`
	DataURI      string `json:"data_uri"`
	IsWebRunning bool   `json:"is_web_running"`
}

type TallyDiagnostics struct {
	Success         bool   `json:"success"`
	IP              string `json:"ip"`
	DeviceName      string `json:"device_name"`
	SubnetMask      string `json:"subnet_mask"`
	Gateway         string `json:"gateway"`
	Signal          string `json:"signal"`
	BatteryVoltage  string `json:"battery_voltage"`
	StaticIP        string `json:"static_ip"`
	FirmwareVersion string `json:"firmware_version"`
	Status          string `json:"status"`
	Error           string `json:"error,omitempty"`
}

type PreferencesPatch struct {
	SaveOnExit        bool   `json:"save_on_exit"`
	SaveWindow        bool   `json:"save_window"`
	RemoteDisplayMode bool   `json:"remotedisplay_mode"`
	TouchMode         bool   `json:"touch_mode"`
	AutoServer        bool   `json:"auto_server"`
	AutoWebTally      bool   `json:"auto_web_tally"`
	AutoObs           bool   `json:"auto_obs"`
	AutoVmix          bool   `json:"auto_vmix"`
	AutoAtem          bool   `json:"auto_atem"`
	AutoRoland        bool   `json:"auto_roland"`
	AutoTsl           bool   `json:"auto_tsl"`
	AutoOsc           bool   `json:"auto_osc"`
	AutoSerial        bool   `json:"auto_serial"`
	ThemeMode         string `json:"theme_mode"`
}

type App struct {
	ctx            context.Context
	cfgPath        string
	cfg            config.ConfigV2
	importedFromV1 bool

	mu   sync.RWMutex
	rows []TallyRowState

	tallyServer  *protocols.TallyServer
	webServer    *webserver.WebTallyServer
	atemClient   *protocols.AtemHardwareClient
	vmixClient   *protocols.VmixTallyClient
	obsClient    *protocols.ObsTallyClient
	rolandClient *protocols.RolandTallyClient
	tslSender    *protocols.TslUmdSender
	oscBridge    *protocols.OscTallyBridge
	serialDriver *protocols.SerialTallyDriver

	errMsg map[string]string

	broadcastMu        sync.Mutex
	lastBroadcastAt    time.Time
	broadcastScheduled bool

	lastStatusSig string
	pollCancel    context.CancelFunc
	pollWg        sync.WaitGroup
	shutdownOnce  sync.Once
	lastReport    protocols.ShutdownReport
}

func NewApp(cfgPath string, cfg config.ConfigV2, importedFromV1 bool) *App {
	a := &App{
		cfgPath:        cfgPath,
		cfg:            cfg,
		importedFromV1: importedFromV1,
		rows:           make([]TallyRowState, config.MaxTallyRows),
		errMsg:         make(map[string]string),
	}
	for i := 0; i < config.MaxTallyRows; i++ {
		scene := fmt.Sprintf("Cam %d", i+1)
		if i < len(cfg.Scenes) && cfg.Scenes[i] != "" {
			scene = cfg.Scenes[i]
		}
		a.rows[i] = TallyRowState{
			Index: i,
			Scene: scene,
			Led1:  "Off",
		}
	}

	a.tallyServer = protocols.NewTallyServer(
		cfg.ServerPort,
		100,
		func() { a.emitClientsUpdate() },
		func(_ string) { a.emitClientsUpdate() },
	)
	a.webServer = webserver.NewWebTallyServer(
		cfg.WebPort,
		func() { a.emitClientsUpdate() },
		func() []protocols.TallyItem { return a.buildTallyItems() },
	)
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) domReady(ctx context.Context) {
	a.ctx = ctx
	winutil.ApplyWindowTheme(appWindowClassName, a.isDarkTheme())

	pollCtx, cancel := context.WithCancel(context.Background())
	a.pollCancel = cancel
	a.pollWg.Add(1)
	go a.statusPollLoop(pollCtx)

	go a.runAutoStart()
}

func (a *App) beforeClose(ctx context.Context) bool {
	a.ctx = ctx
	a.ShutdownAll(3 * time.Second)
	return false
}

func (a *App) shutdown(ctx context.Context) {
	a.ctx = ctx
	a.ShutdownAll(3 * time.Second)
}

func (a *App) isDarkTheme() bool {
	a.mu.RLock()
	mode := a.cfg.ThemeMode
	a.mu.RUnlock()
	return mode != "Light"
}

func (a *App) runAutoStart() {
	time.Sleep(150 * time.Millisecond)
	a.mu.RLock()
	cfg := a.cfg
	a.mu.RUnlock()

	if cfg.AutoServer {
		_ = a.ToggleServer(cfg.ServerPort)
	}
	if cfg.AutoWebTally {
		_ = a.ToggleWebServer(cfg.WebPort)
	}
	if cfg.AutoVmix && strings.TrimSpace(cfg.VmixHost) != "" {
		_ = a.ToggleVmix(cfg.VmixHost, cfg.VmixPort)
	}
	if cfg.AutoObs && strings.TrimSpace(cfg.ObsHost) != "" {
		_ = a.ToggleObs(cfg.ObsHost, cfg.ObsPort, cfg.ObsPass, cfg.ObsMatchType)
	}
	if cfg.AutoAtem && strings.TrimSpace(cfg.AtemHost) != "" {
		_ = a.ToggleAtem(cfg.AtemHost)
	}
	if cfg.AutoRoland && strings.TrimSpace(cfg.RolandHost) != "" {
		_ = a.ToggleRoland(cfg.RolandHost, cfg.RolandPort)
	}
	if cfg.AutoTsl {
		_ = a.ToggleTsl(cfg.TslHost, cfg.TslPort)
	}
	if cfg.AutoOsc {
		_ = a.ToggleOsc(cfg.OscHost, cfg.OscPort, cfg.OscListen)
	}
	if cfg.AutoSerial && strings.TrimSpace(cfg.SerialPort) != "" && cfg.SerialPort != "No Ports Found" {
		_ = a.ToggleSerial(cfg.SerialPort, cfg.SerialProto)
	}
}

func (a *App) statusPollLoop(ctx context.Context) {
	defer a.pollWg.Done()
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			statuses := a.computeStatuses()
			sig := statusSignature(statuses)
			a.mu.Lock()
			changed := sig != a.lastStatusSig
			if changed {
				a.lastStatusSig = sig
			}
			a.mu.Unlock()
			if changed {
				a.emitEvent("services:status", statuses)
			}
		}
	}
}

func statusSignature(statuses []ModuleStatus) string {
	var b strings.Builder
	for _, s := range statuses {
		b.WriteString(s.Key)
		b.WriteByte(':')
		b.WriteString(s.Label)
		b.WriteByte(':')
		b.WriteString(s.Color)
		b.WriteByte('|')
	}
	return b.String()
}

func (a *App) emitEvent(name string, data any) {
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, name, data)
}

func (a *App) emitStatusUpdate() {
	statuses := a.computeStatuses()
	sig := statusSignature(statuses)
	a.mu.Lock()
	a.lastStatusSig = sig
	a.mu.Unlock()
	a.emitEvent("services:status", statuses)
}

func (a *App) emitClientsUpdate() {
	snap := a.snapshotClients()
	a.emitEvent("clients:update", snap)
	a.emitEvent("tally:state", a.GetVisibleRows())
}

func (a *App) GetInitialState() InitialState {
	a.mu.RLock()
	cfg := a.cfg
	imported := a.importedFromV1
	a.mu.RUnlock()

	return InitialState{
		Config:         cfg,
		ImportedFromV1: imported,
		LanIP:          getLocalIP(),
		Rows:           a.GetVisibleRows(),
		Statuses:       a.computeStatuses(),
		Clients:        a.snapshotClients(),
		SerialPorts:    []string{cfg.SerialPort},
		Version:        AppVersion,
		Platform:       goruntime.GOOS,
	}
}

func (a *App) GetVisibleRows() []TallyRowState {
	snap := a.snapshotClients()
	activeSet := make(map[int]bool, len(snap.ActiveCamIDs))
	for _, id := range snap.ActiveCamIDs {
		activeSet[id] = true
	}
	serverUp := a.tallyServer.IsRunning() || a.webServer.IsRunning()

	a.mu.RLock()
	count := a.cfg.RowCount
	out := make([]TallyRowState, count)
	for i := 0; i < count; i++ {
		r := a.rows[i]
		r.Online = serverUp && activeSet[i]
		out[i] = r
	}
	a.mu.RUnlock()
	return out
}

func (a *App) snapshotClients() ClientsSnapshot {
	var hw []protocols.HardwareClientInfo
	var reps []protocols.RepeaterSubClient
	if a.tallyServer.IsRunning() {
		hw, reps = a.tallyServer.SnapshotClients()
	}
	var web []protocols.WebClientInfo
	if a.webServer.IsRunning() {
		web = a.webServer.SnapshotClients()
	}

	activeMap := make(map[int]bool)
	for _, c := range hw {
		if c.IsInitialized && c.TallyID >= 0 {
			activeMap[c.TallyID] = true
		}
	}
	for _, r := range reps {
		if r.Role >= 0 {
			activeMap[r.Role] = true
		}
	}
	for _, w := range web {
		if w.CamIdx >= 0 {
			activeMap[w.CamIdx] = true
		}
	}
	activeIDs := make([]int, 0, len(activeMap))
	for id := range activeMap {
		activeIDs = append(activeIDs, id)
	}

	return ClientsSnapshot{
		Hardware:     hw,
		Repeaters:    reps,
		Web:          web,
		ActiveCamIDs: activeIDs,
	}
}

func (a *App) computeStatuses() []ModuleStatus {
	a.mu.RLock()
	cfg := a.cfg
	errs := make(map[string]string, len(a.errMsg))
	for k, v := range a.errMsg {
		errs[k] = v
	}
	atem := a.atemClient
	vmix := a.vmixClient
	obs := a.obsClient
	roland := a.rolandClient
	tsl := a.tslSender
	osc := a.oscBridge
	ser := a.serialDriver
	a.mu.RUnlock()

	srvStatus := ModuleStatus{Key: "server", Label: "● Idle", Color: "idle"}
	if a.tallyServer.IsRunning() {
		srvStatus = ModuleStatus{Key: "server", Label: "● Online", Color: "online"}
	} else if errs["server"] != "" {
		srvStatus = ModuleStatus{Key: "server", Label: "● " + errs["server"], Color: "error"}
	}

	webStatus := ModuleStatus{Key: "web", Label: fmt.Sprintf("● Web Tally: Stopped"), Color: "idle"}
	if a.webServer.IsRunning() {
		webStatus = ModuleStatus{Key: "web", Label: fmt.Sprintf("● Online (:%d)", a.webServer.ActualPort()), Color: "online"}
	} else if errs["web"] != "" {
		webStatus = ModuleStatus{Key: "web", Label: "● " + errs["web"], Color: "error"}
	}

	atemStatus := ModuleStatus{Key: "atem", Label: "● Idle", Color: "idle"}
	if atem != nil && atem.IsRunning() {
		if atem.IsConnected() {
			atemStatus = ModuleStatus{Key: "atem", Label: "● Connected", Color: "online"}
		} else {
			atemStatus = ModuleStatus{Key: "atem", Label: "● Connecting...", Color: "connecting"}
		}
	} else if errs["atem"] != "" {
		atemStatus = ModuleStatus{Key: "atem", Label: "● " + errs["atem"], Color: "error"}
	}

	vmixStatus := ModuleStatus{Key: "vmix", Label: "● Idle", Color: "idle"}
	if vmix != nil && vmix.IsRunning() {
		if vmix.IsConnected() {
			vmixStatus = ModuleStatus{Key: "vmix", Label: "● Connected", Color: "online"}
		} else {
			vmixStatus = ModuleStatus{Key: "vmix", Label: "● Connecting...", Color: "connecting"}
		}
	} else if errs["vmix"] != "" {
		vmixStatus = ModuleStatus{Key: "vmix", Label: "● " + errs["vmix"], Color: "error"}
	}

	obsStatus := ModuleStatus{Key: "obs", Label: "● Idle", Color: "idle"}
	if obs != nil && obs.IsRunning() {
		if obs.IsConnected() {
			obsStatus = ModuleStatus{Key: "obs", Label: "● Connected", Color: "online"}
		} else {
			obsStatus = ModuleStatus{Key: "obs", Label: "● Connecting...", Color: "connecting"}
		}
	} else if errs["obs"] != "" {
		obsStatus = ModuleStatus{Key: "obs", Label: "● " + errs["obs"], Color: "error"}
	}

	rolandStatus := ModuleStatus{Key: "roland", Label: "● Idle", Color: "idle"}
	if roland != nil && roland.IsRunning() {
		if roland.IsConnected() {
			rolandStatus = ModuleStatus{Key: "roland", Label: "● Connected", Color: "online"}
		} else {
			rolandStatus = ModuleStatus{Key: "roland", Label: "● Connecting...", Color: "connecting"}
		}
	} else if errs["roland"] != "" {
		rolandStatus = ModuleStatus{Key: "roland", Label: "● " + errs["roland"], Color: "error"}
	}

	tslStatus := ModuleStatus{Key: "tsl", Label: "● Idle", Color: "idle"}
	if tsl != nil && tsl.IsRunning() {
		tslStatus = ModuleStatus{Key: "tsl", Label: "● Online", Color: "online"}
	} else if errs["tsl"] != "" {
		tslStatus = ModuleStatus{Key: "tsl", Label: "● " + errs["tsl"], Color: "error"}
	}

	oscStatus := ModuleStatus{Key: "osc", Label: "● Idle", Color: "idle"}
	if osc != nil && osc.IsRunning() {
		oscStatus = ModuleStatus{Key: "osc", Label: "● Online", Color: "online"}
	} else if errs["osc"] != "" {
		oscStatus = ModuleStatus{Key: "osc", Label: "● " + errs["osc"], Color: "error"}
	}

	serStatus := ModuleStatus{Key: "serial", Label: "● Idle", Color: "idle"}
	if ser != nil && ser.IsRunning() {
		serStatus = ModuleStatus{Key: "serial", Label: "● Online", Color: "online"}
	} else if errs["serial"] != "" {
		serStatus = ModuleStatus{Key: "serial", Label: "● " + errs["serial"], Color: "error"}
	}

	rdStatus := ModuleStatus{Key: "remotedisplay", Label: "● Idle", Color: "idle"}
	if cfg.RemoteDisplayMode {
		if a.tallyServer.IsRunning() {
			rdStatus = ModuleStatus{Key: "remotedisplay", Label: "● Ready", Color: "online"}
		} else {
			rdStatus = ModuleStatus{Key: "remotedisplay", Label: "● Needs Server", Color: "connecting"}
		}
	}

	return []ModuleStatus{
		srvStatus, webStatus, atemStatus, vmixStatus, obsStatus,
		rolandStatus, tslStatus, oscStatus, serStatus, rdStatus,
	}
}

// --- TALLY ROW OPERATIONS ---

func (a *App) SetLed1State(idx int, state string) {
	a.mu.Lock()
	if idx >= 0 && idx < len(a.rows) {
		switch state {
		case "Prog", "Prev", "ATT", "Off":
			a.rows[idx].Led1 = state
		}
	}
	a.mu.Unlock()
	a.emitEvent("tally:state", a.GetVisibleRows())
	a.triggerBroadcast()
}

func (a *App) ToggleLed2Color(idx int, color string) {
	a.mu.Lock()
	if idx >= 0 && idx < len(a.rows) {
		switch color {
		case "R":
			a.rows[idx].Led2R = !a.rows[idx].Led2R
		case "G":
			a.rows[idx].Led2G = !a.rows[idx].Led2G
		case "B":
			a.rows[idx].Led2B = !a.rows[idx].Led2B
		}
	}
	a.mu.Unlock()
	a.emitEvent("tally:state", a.GetVisibleRows())
	a.triggerBroadcast()
}

func (a *App) SetSceneName(idx int, name string) {
	a.mu.Lock()
	if idx >= 0 && idx < len(a.rows) {
		a.rows[idx].Scene = name
		a.cfg.Scenes[idx] = name
	}
	a.mu.Unlock()
	a.triggerBroadcast()
}

func (a *App) AddTallyRow() []TallyRowState {
	a.mu.Lock()
	if a.cfg.RowCount < config.MaxTallyRows {
		a.cfg.RowCount++
	}
	a.mu.Unlock()
	rows := a.GetVisibleRows()
	a.emitEvent("tally:state", rows)
	a.triggerBroadcast()
	return rows
}

func (a *App) RemoveTallyRow(idx int) []TallyRowState {
	a.mu.Lock()
	count := a.cfg.RowCount
	if idx >= 0 && idx < count && count > 1 {
		for i := idx; i < count-1; i++ {
			a.rows[i] = a.rows[i+1]
			a.rows[i].Index = i
			a.cfg.Scenes[i] = a.rows[i].Scene
		}
		last := count - 1
		a.rows[last] = TallyRowState{
			Index: last,
			Scene: fmt.Sprintf("Cam %d", last+1),
			Led1:  "Off",
		}
		a.cfg.Scenes[last] = a.rows[last].Scene
		a.cfg.RowCount--
	}
	a.mu.Unlock()
	rows := a.GetVisibleRows()
	a.emitEvent("tally:state", rows)
	a.emitClientsUpdate()
	a.broadcastAllTally()
	a.saveConfigQuiet()
	return rows
}

func (a *App) ClearAllTallies() []TallyRowState {
	a.mu.Lock()
	for i := 0; i < a.cfg.RowCount; i++ {
		a.rows[i].Led1 = "Off"
		a.rows[i].Led2R = false
		a.rows[i].Led2G = false
		a.rows[i].Led2B = false
	}
	a.mu.Unlock()
	rows := a.GetVisibleRows()
	a.emitEvent("tally:state", rows)
	a.broadcastAllTally()
	return rows
}

// --- REMOTE DISPLAY (I2C) ---

func (a *App) SetRemoteDisplayTarget(target string) int {
	a.mu.Lock()
	a.cfg.RemoteDisplayTarget = target
	mode := a.cfg.RemoteDisplayModeVal
	if strings.HasPrefix(target, "Cam ") {
		if n, err := strconv.Atoi(strings.TrimPrefix(target, "Cam ")); err == nil && n >= 1 && n <= config.MaxTallyRows {
			mode = a.cfg.RemoteDisplayDisplayModes[n-1]
		}
	}
	a.mu.Unlock()
	return mode
}

func (a *App) SendRemoteDisplayCommand(target string, mode int, msg string) {
	msg = strings.TrimSpace(msg)
	a.mu.Lock()
	a.cfg.RemoteDisplayTarget = target
	a.cfg.RemoteDisplayModeVal = mode
	if target == "ALL" {
		for i := range a.cfg.RemoteDisplayDisplayModes {
			a.cfg.RemoteDisplayDisplayModes[i] = mode
		}
	} else if strings.HasPrefix(target, "Cam ") {
		if n, err := strconv.Atoi(strings.TrimPrefix(target, "Cam ")); err == nil && n >= 1 && n <= config.MaxTallyRows {
			a.cfg.RemoteDisplayDisplayModes[n-1] = mode
		}
	}
	if msg != "" {
		a.cfg.RemoteDisplayMsg = msg
	} else {
		a.cfg.RemoteDisplayMsg = ""
	}
	a.mu.Unlock()
	a.broadcastAllTally()
}

// --- EXTERNAL INPUT CALLBACK ---

func (a *App) onExternalTallyUpdate(flags []uint8) {
	a.mu.Lock()
	count := a.cfg.RowCount
	changed := false
	for i, f := range flags {
		if i >= count {
			break
		}
		v := "Off"
		if f == 1 || (f&0x01) != 0 {
			v = "Prog"
		} else if f == 2 || (f&0x02) != 0 {
			v = "Prev"
		} else if f == 32 || (f&0x20) != 0 {
			v = "ATT"
		}
		if a.rows[i].Led1 != v {
			a.rows[i].Led1 = v
			changed = true
		}
	}
	a.mu.Unlock()
	if changed {
		a.emitEvent("tally:state", a.GetVisibleRows())
		a.triggerBroadcast()
	}
}

func (a *App) onOscTrigger(address string, args []any) {
	parts := strings.Split(strings.Trim(address, "/"), "/")
	if len(parts) < 3 || !strings.EqualFold(parts[0], "tally") {
		return
	}
	camIdx, err := strconv.Atoi(parts[1])
	if err != nil {
		return
	}
	camIdx-- // 1-based in OSC path
	cmd := strings.ToLower(parts[2])
	val := 1
	if len(args) > 0 {
		switch v := args[0].(type) {
		case int:
			val = v
		case float64:
			if v == 0 {
				val = 0
			}
		}
	}

	a.mu.RLock()
	count := a.cfg.RowCount
	a.mu.RUnlock()
	if camIdx < 0 || camIdx >= count {
		return
	}

	switch cmd {
	case "program", "prog", "pgm":
		if val != 0 {
			a.SetLed1State(camIdx, "Prog")
		} else {
			a.SetLed1State(camIdx, "Off")
		}
	case "preview", "prev", "pvw":
		if val != 0 {
			a.SetLed1State(camIdx, "Prev")
		} else {
			a.SetLed1State(camIdx, "Off")
		}
	case "off", "clear":
		a.SetLed1State(camIdx, "Off")
	}
}

// --- BROADCAST COALESCER ---

func (a *App) triggerBroadcast() {
	a.broadcastMu.Lock()
	defer a.broadcastMu.Unlock()

	elapsed := time.Since(a.lastBroadcastAt)
	if elapsed >= 16*time.Millisecond {
		a.lastBroadcastAt = time.Now()
		go a.broadcastAllTally()
		return
	}
	if !a.broadcastScheduled {
		a.broadcastScheduled = true
		wait := 16*time.Millisecond - elapsed
		time.AfterFunc(wait, func() {
			a.broadcastMu.Lock()
			a.broadcastScheduled = false
			a.lastBroadcastAt = time.Now()
			a.broadcastMu.Unlock()
			a.broadcastAllTally()
		})
	}
}

func (a *App) buildTallyItems() []protocols.TallyItem {
	a.mu.RLock()
	defer a.mu.RUnlock()
	items := make([]protocols.TallyItem, config.MaxTallyRows)
	for i := 0; i < config.MaxTallyRows; i++ {
		var flag uint8
		lbl := a.rows[i].Scene
		if lbl == "" {
			lbl = fmt.Sprintf("Cam %d", i+1)
		}
		var prog, prev, att bool
		var r, g, b bool
		if i < a.cfg.RowCount {
			switch a.rows[i].Led1 {
			case "Prog":
				flag |= 0x01
				prog = true
			case "Prev":
				flag |= 0x02
				prev = true
			case "ATT":
				flag |= 0x20
				att = true
			}
			if a.rows[i].Led2R {
				flag |= 0x04
				r = true
			}
			if a.rows[i].Led2G {
				flag |= 0x08
				g = true
			}
			if a.rows[i].Led2B {
				flag |= 0x10
				b = true
			}
			if (flag & 0x1C) != 0 {
				flag |= 0x40
			}
		}
		items[i] = protocols.TallyItem{
			Index: i,
			Label: lbl,
			Flag:  flag,
			Prog:  prog,
			Prev:  prev,
			Att:   att,
			Led2R: r,
			Led2G: g,
			Led2B: b,
		}
	}
	return items
}

func (a *App) broadcastAllTally() {
	items := a.buildTallyItems()

	a.mu.RLock()
	count := a.cfg.RowCount
	modes := make([]int, len(a.cfg.RemoteDisplayDisplayModes))
	copy(modes, a.cfg.RemoteDisplayDisplayModes)
	msg := a.cfg.RemoteDisplayMsg
	tsl := a.tslSender
	osc := a.oscBridge
	ser := a.serialDriver
	a.mu.RUnlock()

	var udpFlags [120]byte
	for i := 0; i < config.MaxTallyRows; i++ {
		udpFlags[i] = items[i].Flag
		if i < len(modes) {
			udpFlags[41+i] = byte(modes[i])
		}
	}
	// Remote message ASCII bytes at 82..105, length at 106
	msgBytes := make([]byte, 0, 24)
	for i := 0; i < len(msg) && len(msgBytes) < 24; i++ {
		if msg[i] < 128 {
			msgBytes = append(msgBytes, msg[i])
		}
	}
	copy(udpFlags[82:106], msgBytes)
	udpFlags[106] = byte(len(msgBytes))

	a.tallyServer.SetTallyFlagsBatch(120, udpFlags[:])

	activeItems := items[:count]
	if tsl != nil && tsl.IsRunning() && len(activeItems) > 0 {
		tsl.SendBulkTally(activeItems)
	}
	if osc != nil && osc.IsRunning() && len(activeItems) > 0 {
		osc.SendBulkTally(activeItems)
	}
	if ser != nil && ser.IsRunning() && len(activeItems) > 0 {
		ser.SendTallyStates(activeItems)
	}
	if a.webServer.IsRunning() {
		a.webServer.BroadcastBulk(items)
	}
}

// --- SERVICE TOGGLES ---

func (a *App) ToggleServer(port int) string {
	if port <= 0 || port > 65535 {
		port = 9910
	}
	a.mu.Lock()
	a.cfg.ServerPort = port
	a.errMsg["server"] = ""
	a.mu.Unlock()

	if !a.tallyServer.IsRunning() {
		if err := a.tallyServer.Start(port); err != nil {
			a.mu.Lock()
			a.errMsg["server"] = "Port Error"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return err.Error()
		}
		a.broadcastAllTally()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = a.tallyServer.Stop(ctx)
		a.emitClientsUpdate()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) ToggleWebServer(port int) string {
	if port <= 0 || port > 65535 {
		port = 8080
	}
	a.mu.Lock()
	a.cfg.WebPort = port
	a.errMsg["web"] = ""
	a.mu.Unlock()

	if !a.webServer.IsRunning() {
		if err := a.webServer.Start(port); err != nil {
			a.mu.Lock()
			a.errMsg["web"] = "Bind Error"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return err.Error()
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = a.webServer.Stop(ctx)
		a.emitClientsUpdate()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) ToggleAtem(host string) string {
	host = strings.TrimSpace(host)
	a.mu.Lock()
	a.cfg.AtemHost = host
	a.errMsg["atem"] = ""
	cur := a.atemClient
	a.mu.Unlock()

	if cur == nil || !cur.IsRunning() {
		if host == "" {
			a.mu.Lock()
			a.errMsg["atem"] = "Invalid IP"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return "Invalid Switcher IP"
		}
		client := protocols.NewAtemHardwareClient(host, 9910, a.onExternalTallyUpdate)
		a.mu.Lock()
		a.atemClient = client
		a.mu.Unlock()
		client.Start()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cur.Stop(ctx)
		a.mu.Lock()
		a.atemClient = nil
		a.mu.Unlock()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) ToggleVmix(host string, port int) string {
	host = strings.TrimSpace(host)
	if port <= 0 || port > 65535 {
		port = 8099
	}
	a.mu.Lock()
	a.cfg.VmixHost = host
	a.cfg.VmixPort = port
	a.errMsg["vmix"] = ""
	cur := a.vmixClient
	a.mu.Unlock()

	if cur == nil || !cur.IsRunning() {
		if host == "" {
			a.mu.Lock()
			a.errMsg["vmix"] = "Invalid IP"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return "Invalid Server IP"
		}
		client := protocols.NewVmixTallyClient(host, port, a.onExternalTallyUpdate)
		a.mu.Lock()
		a.vmixClient = client
		a.mu.Unlock()
		client.Start()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cur.Stop(ctx)
		a.mu.Lock()
		a.vmixClient = nil
		a.mu.Unlock()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) ToggleObs(host string, port int, pass string, matchType string) string {
	host = strings.TrimSpace(host)
	if port <= 0 || port > 65535 {
		port = 4455
	}
	if matchType == "" {
		matchType = "Auto"
	}
	a.mu.Lock()
	a.cfg.ObsHost = host
	a.cfg.ObsPort = port
	a.cfg.ObsPass = pass
	a.cfg.ObsMatchType = matchType
	a.errMsg["obs"] = ""
	cur := a.obsClient
	a.mu.Unlock()

	if cur == nil || !cur.IsRunning() {
		if host == "" {
			a.mu.Lock()
			a.errMsg["obs"] = "Invalid IP"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return "Invalid Server IP"
		}
		client := protocols.NewObsTallyClient(
			host,
			port,
			pass,
			func() map[int]string {
				a.mu.RLock()
				defer a.mu.RUnlock()
				m := make(map[int]string, config.MaxTallyRows)
				for i := 0; i < config.MaxTallyRows; i++ {
					m[i] = a.rows[i].Scene
				}
				return m
			},
			a.onExternalTallyUpdate,
			func() string {
				a.mu.RLock()
				defer a.mu.RUnlock()
				return a.cfg.ObsMatchType
			},
		)
		a.mu.Lock()
		a.obsClient = client
		a.mu.Unlock()
		client.Start()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = cur.Stop(ctx)
		a.mu.Lock()
		a.obsClient = nil
		a.mu.Unlock()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) SetObsMatchType(matchType string) {
	a.mu.Lock()
	a.cfg.ObsMatchType = matchType
	a.mu.Unlock()
}

func (a *App) ToggleRoland(host string, port int) string {
	host = strings.TrimSpace(host)
	if port <= 0 || port > 65535 {
		port = 8023
	}
	a.mu.Lock()
	a.cfg.RolandHost = host
	a.cfg.RolandPort = port
	a.errMsg["roland"] = ""
	cur := a.rolandClient
	a.mu.Unlock()

	if cur == nil || !cur.IsRunning() {
		if host == "" {
			a.mu.Lock()
			a.errMsg["roland"] = "Invalid IP"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return "Invalid Switcher IP"
		}
		client := protocols.NewRolandTallyClient(host, port, a.onExternalTallyUpdate)
		a.mu.Lock()
		a.rolandClient = client
		a.mu.Unlock()
		client.Start()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cur.Stop(ctx)
		a.mu.Lock()
		a.rolandClient = nil
		a.mu.Unlock()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) ToggleTsl(host string, port int) string {
	host = strings.TrimSpace(host)
	if host == "" {
		host = "255.255.255.255"
	}
	if port <= 0 || port > 65535 {
		port = 8900
	}
	a.mu.Lock()
	a.cfg.TslHost = host
	a.cfg.TslPort = port
	a.errMsg["tsl"] = ""
	cur := a.tslSender
	a.mu.Unlock()

	if cur == nil || !cur.IsRunning() {
		sender := protocols.NewTslUmdSender(host, port)
		if err := sender.Start(); err != nil {
			a.mu.Lock()
			a.errMsg["tsl"] = "Error"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return err.Error()
		}
		a.mu.Lock()
		a.tslSender = sender
		a.mu.Unlock()
		a.broadcastAllTally()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cur.Stop(ctx)
		a.mu.Lock()
		a.tslSender = nil
		a.mu.Unlock()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) ToggleOsc(targetHost string, targetPort int, listenPort int) string {
	targetHost = strings.TrimSpace(targetHost)
	if targetHost == "" {
		targetHost = "255.255.255.255"
	}
	if targetPort <= 0 || targetPort > 65535 {
		targetPort = 9000
	}
	if listenPort <= 0 || listenPort > 65535 {
		listenPort = 8000
	}
	a.mu.Lock()
	a.cfg.OscHost = targetHost
	a.cfg.OscPort = targetPort
	a.cfg.OscListen = listenPort
	a.errMsg["osc"] = ""
	cur := a.oscBridge
	a.mu.Unlock()

	if cur == nil || !cur.IsRunning() {
		bridge := protocols.NewOscTallyBridge(targetHost, targetPort, listenPort, a.onOscTrigger)
		if err := bridge.Start(); err != nil {
			a.mu.Lock()
			a.errMsg["osc"] = "Port Error"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return err.Error()
		}
		a.mu.Lock()
		a.oscBridge = bridge
		a.mu.Unlock()
		a.broadcastAllTally()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cur.Stop(ctx)
		a.mu.Lock()
		a.oscBridge = nil
		a.mu.Unlock()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) ToggleSerial(portName string, proto string) string {
	portName = strings.TrimSpace(portName)
	if proto != "USB_Relay" {
		proto = "Arduino"
	}
	a.mu.Lock()
	a.cfg.SerialPort = portName
	a.cfg.SerialProto = proto
	a.errMsg["serial"] = ""
	cur := a.serialDriver
	a.mu.Unlock()

	if cur == nil || !cur.IsRunning() {
		if portName == "" || portName == "No Ports Found" {
			a.mu.Lock()
			a.errMsg["serial"] = "Port Error"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return "No COM port selected"
		}
		drv := protocols.NewSerialTallyDriver(portName, 115200, proto)
		if err := drv.Start(); err != nil {
			a.mu.Lock()
			a.errMsg["serial"] = "Port Error"
			a.mu.Unlock()
			a.emitStatusUpdate()
			return err.Error()
		}
		a.mu.Lock()
		a.serialDriver = drv
		a.mu.Unlock()
		a.broadcastAllTally()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cur.Stop(ctx)
		a.mu.Lock()
		a.serialDriver = nil
		a.mu.Unlock()
	}
	a.emitStatusUpdate()
	return ""
}

func (a *App) RefreshSerialPorts() []string {
	return protocols.ListSerialPorts()
}

func (a *App) SetWebClientCam(sid string, camIdx int) {
	a.webServer.ForceClientCam(sid, camIdx)
	a.broadcastAllTally()
}

// --- SETTINGS, THEME, QR, DIAGNOSTICS ---

func (a *App) SetThemeMode(mode string) string {
	if mode != "Dark" && mode != "Light" && mode != "System" {
		mode = "Dark"
	}
	a.mu.Lock()
	a.cfg.ThemeMode = mode
	a.mu.Unlock()
	winutil.ApplyWindowTheme(appWindowClassName, mode != "Light")
	a.saveConfigQuiet()
	return mode
}

func (a *App) UpdatePreferences(patch PreferencesPatch) config.ConfigV2 {
	a.mu.Lock()
	a.cfg.SaveOnExit = patch.SaveOnExit
	a.cfg.SaveWindow = patch.SaveWindow
	a.cfg.RemoteDisplayMode = patch.RemoteDisplayMode
	a.cfg.TouchMode = patch.TouchMode
	a.cfg.AutoServer = patch.AutoServer
	a.cfg.AutoWebTally = patch.AutoWebTally
	a.cfg.AutoObs = patch.AutoObs
	a.cfg.AutoVmix = patch.AutoVmix
	a.cfg.AutoAtem = patch.AutoAtem
	a.cfg.AutoRoland = patch.AutoRoland
	a.cfg.AutoTsl = patch.AutoTsl
	a.cfg.AutoOsc = patch.AutoOsc
	a.cfg.AutoSerial = patch.AutoSerial
	if patch.ThemeMode != "" {
		a.cfg.ThemeMode = patch.ThemeMode
	}
	cfgCopy := a.cfg
	a.mu.Unlock()

	winutil.ApplyWindowTheme(appWindowClassName, cfgCopy.ThemeMode != "Light")
	a.emitStatusUpdate()
	a.saveConfigQuiet()
	return cfgCopy
}

func (a *App) SaveLayoutSizes(leftColW int, bottomPanelH int, bottomSplitPct float64) {
	a.mu.Lock()
	a.cfg.LeftColW = leftColW
	a.cfg.BottomPanelH = bottomPanelH
	a.cfg.BottomSplitPct = bottomSplitPct
	a.cfg.Normalize()
	shouldSave := a.cfg.SaveWindow && a.cfg.SaveOnExit
	a.mu.Unlock()
	if shouldSave {
		a.saveConfigQuiet()
	}
}

func (a *App) UpdateEndpointFields(serverPort, webPort int, atemHost, vmixHost string, vmixPort int, obsHost string, obsPort int, obsPass, obsMatchType, rolandHost string, rolandPort int, tslHost string, tslPort int, oscHost string, oscPort, oscListen int, serialPort, serialProto string) {
	a.mu.Lock()
	if serverPort > 0 {
		a.cfg.ServerPort = serverPort
	}
	if webPort > 0 {
		a.cfg.WebPort = webPort
	}
	a.cfg.AtemHost = atemHost
	a.cfg.VmixHost = vmixHost
	if vmixPort > 0 {
		a.cfg.VmixPort = vmixPort
	}
	a.cfg.ObsHost = obsHost
	if obsPort > 0 {
		a.cfg.ObsPort = obsPort
	}
	a.cfg.ObsPass = obsPass
	if obsMatchType != "" {
		a.cfg.ObsMatchType = obsMatchType
	}
	a.cfg.RolandHost = rolandHost
	if rolandPort > 0 {
		a.cfg.RolandPort = rolandPort
	}
	a.cfg.TslHost = tslHost
	if tslPort > 0 {
		a.cfg.TslPort = tslPort
	}
	a.cfg.OscHost = oscHost
	if oscPort > 0 {
		a.cfg.OscPort = oscPort
	}
	if oscListen > 0 {
		a.cfg.OscListen = oscListen
	}
	if serialPort != "" {
		a.cfg.SerialPort = serialPort
	}
	if serialProto != "" {
		a.cfg.SerialProto = serialProto
	}
	a.mu.Unlock()
}

func (a *App) GenerateWebQR() QRResult {
	a.mu.RLock()
	port := a.cfg.WebPort
	a.mu.RUnlock()
	if a.webServer.IsRunning() {
		port = a.webServer.ActualPort()
	}
	if port <= 0 {
		port = 8080
	}
	urlStr := fmt.Sprintf("http://%s:%d", getLocalIP(), port)
	pngBytes, err := qrcode.Encode(urlStr, qrcode.Medium, 256)
	dataURI := ""
	if err == nil {
		dataURI = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	}
	return QRResult{
		URL:          urlStr,
		DataURI:      dataURI,
		IsWebRunning: a.webServer.IsRunning(),
	}
}

func (a *App) FetchTallyDiagnostics(ip string) TallyDiagnostics {
	ip = strings.TrimSpace(ip)
	if ip == "" || ip == "No Tally Connected" {
		return TallyDiagnostics{Success: false, Error: "No tally device selected"}
	}

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://%s/", ip))
	if err != nil {
		return TallyDiagnostics{Success: false, IP: ip, Error: err.Error()}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return TallyDiagnostics{Success: false, IP: ip, Error: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if err != nil {
		return TallyDiagnostics{Success: false, IP: ip, Error: err.Error()}
	}
	text := string(bodyBytes)

	getVal := func(key string) string {
		idx := strings.Index(text, key)
		if idx == -1 {
			return "Unknown"
		}
		rest := text[idx+len(key):]
		end := strings.Index(rest, "</div>")
		if end == -1 {
			return "N/A"
		}
		return strings.TrimSpace(rest[:end])
	}

	status := "Disconnected"
	if strings.Contains(text, "status-on") {
		status = "Connected"
	}

	return TallyDiagnostics{
		Success:         true,
		IP:              ip,
		DeviceName:      getVal("Device Name:</strong>"),
		SubnetMask:      getVal("Subnet Mask:</strong>"),
		Gateway:         getVal("Gateway:</strong>"),
		Signal:          getVal("Signal:</strong>"),
		BatteryVoltage:  getVal("Battery Voltage:</strong>"),
		StaticIP:        getVal("Static IP:</strong>"),
		FirmwareVersion: getVal("Firmware Version:</strong>"),
		Status:          status,
	}
}

func (a *App) OpenExternalURL(urlStr string) {
	if a.ctx != nil && urlStr != "" {
		runtime.BrowserOpenURL(a.ctx, urlStr)
	}
}

// --- PROPRIETARY WINDOW CONTROLS ---

func (a *App) MinimizeWindow() {
	if a.ctx != nil {
		runtime.WindowMinimise(a.ctx)
	}
}

func (a *App) ToggleMaximizeWindow() bool {
	if a.ctx == nil {
		return false
	}
	runtime.WindowToggleMaximise(a.ctx)
	return runtime.WindowIsMaximised(a.ctx)
}

func (a *App) IsWindowMaximised() bool {
	if a.ctx == nil {
		return false
	}
	return runtime.WindowIsMaximised(a.ctx)
}

func (a *App) RequestQuit() protocols.ShutdownReport {
	report := a.ShutdownAll(3 * time.Second)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
	return report
}

// --- VERIFIED SHUTDOWN ---

func (a *App) saveConfigQuiet() {
	a.mu.RLock()
	cfg := a.cfg
	path := a.cfgPath
	for i := 0; i < config.MaxTallyRows; i++ {
		cfg.Scenes[i] = a.rows[i].Scene
	}
	a.mu.RUnlock()

	if !cfg.SaveOnExit || path == "" {
		return
	}
	_ = config.SaveAtomic(path, cfg)
}

// ShutdownAll stops every active protocol server/client concurrently, saves config atomically,
// and explicitly verifies that every single service reports IsRunning() == false.
func (a *App) ShutdownAll(timeout time.Duration) protocols.ShutdownReport {
	a.shutdownOnce.Do(func() {
		start := time.Now()
		if timeout <= 0 {
			timeout = 3 * time.Second
		}

		if a.pollCancel != nil {
			a.pollCancel()
			a.pollWg.Wait()
		}

		// Capture window dimensions & state while Wails context is alive
		if a.ctx != nil {
			a.mu.Lock()
			if a.cfg.SaveWindow {
				if runtime.WindowIsMaximised(a.ctx) {
					a.cfg.WindowState = "maximized"
				} else if runtime.WindowIsMinimised(a.ctx) {
					a.cfg.WindowState = "minimized"
				} else {
					a.cfg.WindowState = "normal"
					w, h := runtime.WindowGetSize(a.ctx)
					if w >= 960 && h >= 620 {
						a.cfg.WindowW = w
						a.cfg.WindowH = h
					}
				}
			}
			a.mu.Unlock()
		}

		a.saveConfigQuiet()

		a.mu.RLock()
		var services []protocols.Service
		if a.tallyServer != nil {
			services = append(services, a.tallyServer)
		}
		if a.webServer != nil {
			services = append(services, a.webServer)
		}
		if a.vmixClient != nil {
			services = append(services, a.vmixClient)
		}
		if a.obsClient != nil {
			services = append(services, a.obsClient)
		}
		if a.atemClient != nil {
			services = append(services, a.atemClient)
		}
		if a.rolandClient != nil {
			services = append(services, a.rolandClient)
		}
		if a.tslSender != nil {
			services = append(services, a.tslSender)
		}
		if a.oscBridge != nil {
			services = append(services, a.oscBridge)
		}
		if a.serialDriver != nil {
			services = append(services, a.serialDriver)
		}
		a.mu.RUnlock()

		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		results := make([]protocols.ShutdownItemResult, 0, len(services))
		var resMu sync.Mutex
		var wg sync.WaitGroup

		for _, svc := range services {
			if svc == nil {
				continue
			}
			wasActive := svc.IsRunning()
			wg.Add(1)
			go func(s protocols.Service, active bool) {
				defer wg.Done()
				var errStr string
				if active {
					if err := s.Stop(ctx); err != nil {
						errStr = err.Error()
					}
				}
				stopped := !s.IsRunning()
				if !stopped {
					// Second verification pass
					retryCtx, retryCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
					if err := s.Stop(retryCtx); err != nil && errStr == "" {
						errStr = err.Error()
					}
					retryCancel()
					stopped = !s.IsRunning()
				}
				resMu.Lock()
				results = append(results, protocols.ShutdownItemResult{
					Name:      s.Name(),
					WasActive: active,
					Stopped:   stopped,
					Error:     errStr,
				})
				resMu.Unlock()
			}(svc, wasActive)
		}

		wg.Wait()

		allStopped := true
		for _, r := range results {
			if !r.Stopped {
				allStopped = false
				break
			}
		}

		a.lastReport = protocols.ShutdownReport{
			AllStopped: allStopped,
			DurationMs: time.Since(start).Milliseconds(),
			Services:   results,
		}
	})
	return a.lastReport
}

func getLocalIP() string {
	conn, err := net.DialTimeout("udp4", "8.8.8.8:80", 300*time.Millisecond)
	if err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
			return addr.IP.String()
		}
	}
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if (iface.Flags&net.FlagUp) == 0 || (iface.Flags&net.FlagLoopback) != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, addr := range addrs {
				if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.To4() != nil {
					return ipnet.IP.String()
				}
			}
		}
	}
	return "127.0.0.1"
}
