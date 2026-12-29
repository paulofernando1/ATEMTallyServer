package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrImportV1ToV2(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")

	v1JSON := `{
    "server_port": "9910",
    "atem_host": "192.168.10.240",
    "roland_host": "192.168.1.100",
    "roland_port": "8023",
    "tsl_host": "255.255.255.255",
    "tsl_port": "8900",
    "osc_host": "255.255.255.255",
    "osc_port": "9000",
    "osc_listen": "8000",
    "serial_port": "COM4",
    "serial_proto": "USB_Relay",
    "vmix_host": "127.0.0.1",
    "vmix_port": "8099",
    "obs_host": "127.0.0.1",
    "obs_port": "4455",
    "obs_pass": "secret123",
    "web_port": "8080",
    "theme_mode": "Dark",
    "save_on_exit": true,
    "auto_server": true,
    "auto_vmix": false,
    "auto_obs": true,
    "auto_atem": false,
    "auto_roland": false,
    "auto_tsl": false,
    "auto_osc": false,
    "auto_serial": false,
    "auto_web_tally": true,
    "obs_match_type": "Automatico",
    "touch_mode": false,
    "remotedisplay_mode": true,
    "remotedisplay_target": "ALL",
    "remotedisplay_mode_val": 6,
    "remotedisplay_display_modes": [6, 6, 6],
    "remotedisplay_msg": "ON AIR",
    "save_window": true,
    "window_state": "zoomed",
    "window_w": 1229,
    "window_h": 815,
    "settings_w": 780,
    "settings_h": 560,
    "row_count": 3,
    "scenes": ["Main Cam", "Wide", "Close"]
}`
	if err := os.WriteFile(cfgPath, []byte(v1JSON), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, imported, err := LoadOrImport(cfgPath)
	if err != nil {
		t.Fatalf("LoadOrImport failed: %v", err)
	}
	if !imported {
		t.Fatalf("expected imported=true on v1 config")
	}
	if cfg.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("expected SchemaVersion=%d, got %d", CurrentSchemaVersion, cfg.SchemaVersion)
	}
	if cfg.ServerPort != 9910 || cfg.WebPort != 8080 || cfg.ObsPort != 4455 {
		t.Fatalf("unexpected ports: server=%d web=%d obs=%d", cfg.ServerPort, cfg.WebPort, cfg.ObsPort)
	}
	if cfg.ObsMatchType != "Auto" {
		t.Fatalf("expected Automatico -> Auto, got %q", cfg.ObsMatchType)
	}
	if cfg.WindowState != "maximized" {
		t.Fatalf("expected zoomed -> maximized, got %q", cfg.WindowState)
	}
	if !cfg.AutoServer || !cfg.AutoObs || !cfg.AutoWebTally {
		t.Fatalf("auto flags lost during migration")
	}
	if len(cfg.Scenes) != MaxTallyRows || cfg.Scenes[0] != "Main Cam" || cfg.Scenes[3] != "Cam 4" {
		t.Fatalf("scenes slice normalization failed: len=%d first=%q fourth=%q", len(cfg.Scenes), cfg.Scenes[0], cfg.Scenes[3])
	}
	if len(cfg.RemoteDisplayDisplayModes) != MaxTallyRows || cfg.RemoteDisplayDisplayModes[0] != 6 || cfg.RemoteDisplayDisplayModes[3] != 0 {
		t.Fatalf("remote display modes normalization failed")
	}

	// Verify backup file created with exact v1 content
	backupBytes, err := os.ReadFile(filepath.Join(dir, "config.v1.backup.json"))
	if err != nil {
		t.Fatalf("expected config.v1.backup.json to exist: %v", err)
	}
	if string(backupBytes) != v1JSON {
		t.Fatalf("backup content differs from original v1 JSON")
	}

	// Verify config.json is now v2 and second load is idempotent (imported=false)
	rawSaved, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var savedMap map[string]any
	if err := json.Unmarshal(rawSaved, &savedMap); err != nil {
		t.Fatal(err)
	}
	if int(savedMap["schema_version"].(float64)) != CurrentSchemaVersion {
		t.Fatalf("expected saved schema_version=2")
	}

	cfg2, imported2, err := LoadOrImport(cfgPath)
	if err != nil {
		t.Fatalf("second LoadOrImport failed: %v", err)
	}
	if imported2 {
		t.Fatalf("expected imported=false on second load of v2 config")
	}
	if cfg2.ObsPass != "secret123" || cfg2.SerialProto != "USB_Relay" || cfg2.RemoteDisplayMsg != "ON AIR" {
		t.Fatalf("unexpected v2 reload values: %+v", cfg2)
	}
	if cfg2.LeftColW != 365 || cfg2.BottomPanelH != 134 || cfg2.BottomSplitPct != 50 {
		t.Fatalf("unexpected default layout sizes after migration: left=%d bottomH=%d split=%.1f", cfg2.LeftColW, cfg2.BottomPanelH, cfg2.BottomSplitPct)
	}
}

func TestLayoutSizesClamp(t *testing.T) {
	cfg := DefaultConfig()
	cfg.LeftColW = 100
	cfg.BottomPanelH = 999
	cfg.BottomSplitPct = 5
	cfg.Normalize()
	if cfg.LeftColW != 260 || cfg.BottomPanelH != 420 || cfg.BottomSplitPct != 22 {
		t.Fatalf("unexpected lower/upper clamp: left=%d bottomH=%d split=%.1f", cfg.LeftColW, cfg.BottomPanelH, cfg.BottomSplitPct)
	}

	cfg.LeftColW = 900
	cfg.BottomPanelH = 20
	cfg.BottomSplitPct = 95
	cfg.Normalize()
	if cfg.LeftColW != 580 || cfg.BottomPanelH != 92 || cfg.BottomSplitPct != 78 {
		t.Fatalf("unexpected upper/lower clamp: left=%d bottomH=%d split=%.1f", cfg.LeftColW, cfg.BottomPanelH, cfg.BottomSplitPct)
	}
}

func TestResolveConfigPathForOS(t *testing.T) {
	never := func(string) bool { return false }
	always := func(string) bool { return true }

	// Windows: portable config.json alongside exe
	winPath := resolveConfigPathForOS("windows", filepath.Join("C:", "Tally", "TallyServerPro.exe"), filepath.Join("C:", "Work"), filepath.Join("C:", "AppData"), filepath.Join("C:", "Temp"), never)
	if winPath != filepath.Join("C:", "Tally", "config.json") {
		t.Fatalf("unexpected Windows path: %s", winPath)
	}

	// macOS .app bundle: must use UserConfigDir even if a file exists inside Contents/MacOS
	macPath := resolveConfigPathForOS("darwin", "/Applications/TallyServerPro.app/Contents/MacOS/TallyServerPro", "/tmp", "/Users/paulo/Library/Application Support", "/var/folders", always)
	expectedMac := filepath.Join("/Users/paulo/Library/Application Support", "TallyServerPro", "config.json")
	if macPath != expectedMac {
		t.Fatalf("expected macOS UserConfigDir path %s, got %s", expectedMac, macPath)
	}

	// Linux installed binary without portable config.json beside it: uses ~/.config/TallyServerPro/config.json
	linuxPath := resolveConfigPathForOS("linux", "/usr/local/bin/TallyServerPro", "/home/paulo", "/home/paulo/.config", "/tmp", never)
	expectedLinux := filepath.Join("/home/paulo/.config", "TallyServerPro", "config.json")
	if linuxPath != expectedLinux {
		t.Fatalf("expected Linux UserConfigDir path %s, got %s", expectedLinux, linuxPath)
	}
}
