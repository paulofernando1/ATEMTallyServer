package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	CurrentSchemaVersion = 2
	MaxTallyRows         = 41
)

// FlexPort accepts either a JSON string ("9910") or a JSON number (9910) when decoding v1/v2 configs.
type FlexPort int

func (p *FlexPort) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*p = 0
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) && strings.HasSuffix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*p = 0
			return nil
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			*p = 0
			return nil
		}
		*p = FlexPort(v)
		return nil
	}
	var num int
	if err := json.Unmarshal(data, &num); err != nil {
		// Fallback for float numbers if any
		var f float64
		if err2 := json.Unmarshal(data, &f); err2 == nil {
			*p = FlexPort(int(f))
			return nil
		}
		return err
	}
	*p = FlexPort(num)
	return nil
}

type ConfigV2 struct {
	SchemaVersion  int    `json:"schema_version"`
	ImportedFromV1 bool   `json:"imported_from_v1,omitempty"`
	ImportedAt     string `json:"imported_at,omitempty"`

	ServerPort int `json:"server_port"`
	WebPort    int `json:"web_port"`

	AtemHost   string `json:"atem_host"`
	RolandHost string `json:"roland_host"`
	RolandPort int    `json:"roland_port"`
	TslHost    string `json:"tsl_host"`
	TslPort    int    `json:"tsl_port"`
	OscHost    string `json:"osc_host"`
	OscPort    int    `json:"osc_port"`
	OscListen  int    `json:"osc_listen"`

	SerialPort  string `json:"serial_port"`
	SerialProto string `json:"serial_proto"`

	VmixHost     string `json:"vmix_host"`
	VmixPort     int    `json:"vmix_port"`
	ObsHost      string `json:"obs_host"`
	ObsPort      int    `json:"obs_port"`
	ObsPass      string `json:"obs_pass"`
	ObsMatchType string `json:"obs_match_type"`

	ThemeMode string `json:"theme_mode"`

	SaveOnExit        bool `json:"save_on_exit"`
	SaveWindow        bool `json:"save_window"`
	TouchMode         bool `json:"touch_mode"`
	RemoteDisplayMode bool `json:"remotedisplay_mode"`

	AutoServer   bool `json:"auto_server"`
	AutoWebTally bool `json:"auto_web_tally"`
	AutoVmix     bool `json:"auto_vmix"`
	AutoObs      bool `json:"auto_obs"`
	AutoAtem     bool `json:"auto_atem"`
	AutoRoland   bool `json:"auto_roland"`
	AutoTsl      bool `json:"auto_tsl"`
	AutoOsc      bool `json:"auto_osc"`
	AutoSerial   bool `json:"auto_serial"`

	RemoteDisplayTarget       string `json:"remotedisplay_target"`
	RemoteDisplayModeVal      int    `json:"remotedisplay_mode_val"`
	RemoteDisplayDisplayModes []int  `json:"remotedisplay_display_modes"`
	RemoteDisplayMsg          string `json:"remotedisplay_msg"`

	WindowState    string  `json:"window_state"`
	WindowW        int     `json:"window_w"`
	WindowH        int     `json:"window_h"`
	SettingsW      int     `json:"settings_w"`
	SettingsH      int     `json:"settings_h"`
	LeftColW       int     `json:"left_col_w"`
	BottomPanelH   int     `json:"bottom_panel_h"`
	BottomSplitPct float64 `json:"bottom_split_pct"`

	RowCount int      `json:"row_count"`
	Scenes   []string `json:"scenes"`
}

// rawV1Config mirrors Python v1 config.json schema (supporting string or int ports and legacy field values).
type rawV1Config struct {
	SchemaVersion             int      `json:"schema_version"`
	ServerPort                FlexPort `json:"server_port"`
	WebPort                   FlexPort `json:"web_port"`
	AtemHost                  string   `json:"atem_host"`
	RolandHost                string   `json:"roland_host"`
	RolandPort                FlexPort `json:"roland_port"`
	TslHost                   string   `json:"tsl_host"`
	TslPort                   FlexPort `json:"tsl_port"`
	OscHost                   string   `json:"osc_host"`
	OscPort                   FlexPort `json:"osc_port"`
	OscListen                 FlexPort `json:"osc_listen"`
	SerialPort                string   `json:"serial_port"`
	SerialProto               string   `json:"serial_proto"`
	VmixHost                  string   `json:"vmix_host"`
	VmixPort                  FlexPort `json:"vmix_port"`
	ObsHost                   string   `json:"obs_host"`
	ObsPort                   FlexPort `json:"obs_port"`
	ObsPass                   string   `json:"obs_pass"`
	ObsMatchType              string   `json:"obs_match_type"`
	ThemeMode                 string   `json:"theme_mode"`
	SaveOnExit                *bool    `json:"save_on_exit"`
	SaveWindow                *bool    `json:"save_window"`
	TouchMode                 *bool    `json:"touch_mode"`
	RemoteDisplayMode         *bool    `json:"remotedisplay_mode"`
	AutoServer                *bool    `json:"auto_server"`
	AutoWebTally              *bool    `json:"auto_web_tally"`
	AutoVmix                  *bool    `json:"auto_vmix"`
	AutoObs                   *bool    `json:"auto_obs"`
	AutoAtem                  *bool    `json:"auto_atem"`
	AutoRoland                *bool    `json:"auto_roland"`
	AutoTsl                   *bool    `json:"auto_tsl"`
	AutoOsc                   *bool    `json:"auto_osc"`
	AutoSerial                *bool    `json:"auto_serial"`
	RemoteDisplayTarget       string   `json:"remotedisplay_target"`
	RemoteDisplayModeVal      *int     `json:"remotedisplay_mode_val"`
	RemoteDisplayDisplayModes []int    `json:"remotedisplay_display_modes"`
	RemoteDisplayMsg          string   `json:"remotedisplay_msg"`
	WindowState               string   `json:"window_state"`
	WindowW                   int      `json:"window_w"`
	WindowH                   int      `json:"window_h"`
	SettingsW                 int      `json:"settings_w"`
	SettingsH                 int      `json:"settings_h"`
	RowCount                  int      `json:"row_count"`
	Scenes                    []string `json:"scenes"`
}

func DefaultConfig() ConfigV2 {
	scenes := make([]string, MaxTallyRows)
	modes := make([]int, MaxTallyRows)
	for i := 0; i < MaxTallyRows; i++ {
		scenes[i] = fmt.Sprintf("Cam %d", i+1)
	}
	defaultSerialPort := ""
	if runtime.GOOS == "windows" {
		defaultSerialPort = "COM1"
	}
	return ConfigV2{
		SchemaVersion:             CurrentSchemaVersion,
		ServerPort:                9910,
		WebPort:                   8080,
		AtemHost:                  "192.168.10.240",
		RolandHost:                "192.168.1.100",
		RolandPort:                8023,
		TslHost:                   "255.255.255.255",
		TslPort:                   8900,
		OscHost:                   "255.255.255.255",
		OscPort:                   9000,
		OscListen:                 8000,
		SerialPort:                defaultSerialPort,
		SerialProto:               "Arduino",
		VmixHost:                  "127.0.0.1",
		VmixPort:                  8099,
		ObsHost:                   "127.0.0.1",
		ObsPort:                   4455,
		ObsPass:                   "",
		ObsMatchType:              "Auto",
		ThemeMode:                 "Dark",
		SaveOnExit:                true,
		SaveWindow:                true,
		TouchMode:                 false,
		RemoteDisplayMode:         false,
		AutoServer:                false,
		AutoWebTally:              false,
		AutoVmix:                  false,
		AutoObs:                   false,
		AutoAtem:                  false,
		AutoRoland:                false,
		AutoTsl:                   false,
		AutoOsc:                   false,
		AutoSerial:                false,
		RemoteDisplayTarget:       "ALL",
		RemoteDisplayModeVal:      0,
		RemoteDisplayDisplayModes: modes,
		RemoteDisplayMsg:          "",
		WindowState:               "normal",
		WindowW:                   1180,
		WindowH:                   740,
		SettingsW:                 780,
		SettingsH:                 560,
		LeftColW:                  365,
		BottomPanelH:              134,
		BottomSplitPct:            50,
		RowCount:                  8,
		Scenes:                    scenes,
	}
}

func (c *ConfigV2) Normalize() {
	def := DefaultConfig()
	c.SchemaVersion = CurrentSchemaVersion

	if c.ServerPort <= 0 || c.ServerPort > 65535 {
		c.ServerPort = def.ServerPort
	}
	if c.WebPort <= 0 || c.WebPort > 65535 {
		c.WebPort = def.WebPort
	}
	if c.RolandPort <= 0 || c.RolandPort > 65535 {
		c.RolandPort = def.RolandPort
	}
	if c.TslPort <= 0 || c.TslPort > 65535 {
		c.TslPort = def.TslPort
	}
	if c.OscPort <= 0 || c.OscPort > 65535 {
		c.OscPort = def.OscPort
	}
	if c.OscListen <= 0 || c.OscListen > 65535 {
		c.OscListen = def.OscListen
	}
	if c.VmixPort <= 0 || c.VmixPort > 65535 {
		c.VmixPort = def.VmixPort
	}
	if c.ObsPort <= 0 || c.ObsPort > 65535 {
		c.ObsPort = def.ObsPort
	}

	if strings.TrimSpace(c.TslHost) == "" {
		c.TslHost = def.TslHost
	}
	if strings.TrimSpace(c.OscHost) == "" {
		c.OscHost = def.OscHost
	}
	if strings.TrimSpace(c.SerialProto) == "" || (c.SerialProto != "Arduino" && c.SerialProto != "USB_Relay") {
		c.SerialProto = def.SerialProto
	}

	switch strings.TrimSpace(c.ObsMatchType) {
	case "Automatico", "Auto", "":
		c.ObsMatchType = "Auto"
	case "Cenas", "Scenes":
		c.ObsMatchType = "Scenes"
	case "Video Source", "Video Sources":
		c.ObsMatchType = "Video Sources"
	default:
		c.ObsMatchType = "Auto"
	}

	switch strings.TrimSpace(c.ThemeMode) {
	case "Dark", "Light", "System":
	default:
		c.ThemeMode = "Dark"
	}

	switch strings.ToLower(strings.TrimSpace(c.WindowState)) {
	case "maximized", "zoomed":
		c.WindowState = "maximized"
	case "minimized", "iconic":
		c.WindowState = "minimized"
	default:
		c.WindowState = "normal"
	}

	if c.WindowW < 960 {
		c.WindowW = def.WindowW
	}
	if c.WindowH < 620 {
		c.WindowH = def.WindowH
	}
	if c.SettingsW < 680 {
		c.SettingsW = def.SettingsW
	}
	if c.SettingsH < 480 {
		c.SettingsH = def.SettingsH
	}
	if c.LeftColW <= 0 {
		c.LeftColW = def.LeftColW
	} else if c.LeftColW < 260 {
		c.LeftColW = 260
	} else if c.LeftColW > 580 {
		c.LeftColW = 580
	}
	if c.BottomPanelH <= 0 {
		c.BottomPanelH = def.BottomPanelH
	} else if c.BottomPanelH < 92 {
		c.BottomPanelH = 92
	} else if c.BottomPanelH > 420 {
		c.BottomPanelH = 420
	}
	if c.BottomSplitPct <= 0 {
		c.BottomSplitPct = def.BottomSplitPct
	} else if c.BottomSplitPct < 22 {
		c.BottomSplitPct = 22
	} else if c.BottomSplitPct > 78 {
		c.BottomSplitPct = 78
	}

	if c.RowCount < 1 {
		c.RowCount = 1
	} else if c.RowCount > MaxTallyRows {
		c.RowCount = MaxTallyRows
	}

	if strings.TrimSpace(c.RemoteDisplayTarget) == "" {
		c.RemoteDisplayTarget = "ALL"
	}

	modes := make([]int, MaxTallyRows)
	copy(modes, c.RemoteDisplayDisplayModes)
	c.RemoteDisplayDisplayModes = modes

	scenes := make([]string, MaxTallyRows)
	for i := 0; i < MaxTallyRows; i++ {
		if i < len(c.Scenes) && c.Scenes[i] != "" {
			scenes[i] = c.Scenes[i]
		} else {
			scenes[i] = fmt.Sprintf("Cam %d", i+1)
		}
	}
	c.Scenes = scenes
}

// ResolveConfigPath locates config.json portably on Windows or in user config dir on Linux/macOS.
func ResolveConfigPath() string {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	exePath, exeErr := os.Executable()
	if exeErr != nil {
		exePath = ""
	}
	userCfgDir, _ := os.UserConfigDir()
	return resolveConfigPathForOS(runtime.GOOS, exePath, cwd, userCfgDir, os.TempDir(), func(p string) bool {
		_, statErr := os.Stat(p)
		return statErr == nil
	})
}

func resolveConfigPathForOS(goos, exePath, cwd, userCfgDir, tempDir string, exists func(string) bool) string {
	if exePath == "" {
		return filepath.Join(cwd, "config.json")
	}
	exeDir := filepath.Dir(exePath)
	candidate := filepath.Join(exeDir, "config.json")
	normExeDir := filepath.ToSlash(filepath.Clean(exeDir))
	inMacAppBundle := goos == "darwin" && strings.Contains(normExeDir, ".app/Contents/MacOS")

	if exists(candidate) && !inMacAppBundle {
		return candidate
	}

	// If running from `go run` temporary build dir, prefer CWD config.json
	cleanTemp := filepath.Clean(tempDir)
	if cleanTemp != "" && strings.HasPrefix(strings.ToLower(filepath.Clean(exeDir)), strings.ToLower(cleanTemp)) {
		return filepath.Join(cwd, "config.json")
	}

	if goos != "windows" && strings.TrimSpace(userCfgDir) != "" {
		return filepath.Join(userCfgDir, "TallyServerPro", "config.json")
	}
	return candidate
}

// LoadOrImport loads config.json; if it detects v1 (schema_version < 2), it creates a single
// backup copy config.v1.backup.json, migrates all settings to v2, and saves atomically.
func LoadOrImport(path string) (ConfigV2, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), false, nil
		}
		return DefaultConfig(), false, err
	}

	// Strip UTF-8 BOM if present
	raw = bytes.TrimPrefix(raw, []byte("\xEF\xBB\xBF"))

	var probe struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return DefaultConfig(), false, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}

	if probe.SchemaVersion >= CurrentSchemaVersion {
		var cfg ConfigV2
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return DefaultConfig(), false, fmt.Errorf("failed parsing v2 config %s: %w", path, err)
		}
		cfg.Normalize()
		return cfg, false, nil
	}

	// Migrate v1 -> v2
	backupPath := filepath.Join(filepath.Dir(path), "config.v1.backup.json")
	if _, statErr := os.Stat(backupPath); errors.Is(statErr, os.ErrNotExist) {
		_ = writeAtomicBytes(backupPath, raw)
	}

	var v1 rawV1Config
	if err := json.Unmarshal(raw, &v1); err != nil {
		return DefaultConfig(), false, fmt.Errorf("failed parsing v1 config %s: %w", path, err)
	}

	cfg := convertV1ToV2(v1)
	cfg.ImportedFromV1 = true
	cfg.ImportedAt = time.Now().UTC().Format(time.RFC3339)
	cfg.Normalize()

	if saveErr := SaveAtomic(path, cfg); saveErr != nil {
		return cfg, true, fmt.Errorf("migrated v1 config in memory but failed saving v2: %w", saveErr)
	}
	return cfg, true, nil
}

func convertV1ToV2(v1 rawV1Config) ConfigV2 {
	cfg := DefaultConfig()

	if v1.ServerPort > 0 {
		cfg.ServerPort = int(v1.ServerPort)
	}
	if v1.WebPort > 0 {
		cfg.WebPort = int(v1.WebPort)
	}
	if v1.AtemHost != "" {
		cfg.AtemHost = v1.AtemHost
	}
	if v1.RolandHost != "" {
		cfg.RolandHost = v1.RolandHost
	}
	if v1.RolandPort > 0 {
		cfg.RolandPort = int(v1.RolandPort)
	}
	if v1.TslHost != "" {
		cfg.TslHost = v1.TslHost
	}
	if v1.TslPort > 0 {
		cfg.TslPort = int(v1.TslPort)
	}
	if v1.OscHost != "" {
		cfg.OscHost = v1.OscHost
	}
	if v1.OscPort > 0 {
		cfg.OscPort = int(v1.OscPort)
	}
	if v1.OscListen > 0 {
		cfg.OscListen = int(v1.OscListen)
	}
	if v1.SerialPort != "" {
		cfg.SerialPort = v1.SerialPort
	}
	if v1.SerialProto != "" {
		cfg.SerialProto = v1.SerialProto
	}
	cfg.VmixHost = v1.VmixHost
	if v1.VmixPort > 0 {
		cfg.VmixPort = int(v1.VmixPort)
	}
	cfg.ObsHost = v1.ObsHost
	if v1.ObsPort > 0 {
		cfg.ObsPort = int(v1.ObsPort)
	}
	cfg.ObsPass = v1.ObsPass
	if v1.ObsMatchType != "" {
		cfg.ObsMatchType = v1.ObsMatchType
	}
	if v1.ThemeMode != "" {
		cfg.ThemeMode = v1.ThemeMode
	}

	if v1.SaveOnExit != nil {
		cfg.SaveOnExit = *v1.SaveOnExit
	}
	if v1.SaveWindow != nil {
		cfg.SaveWindow = *v1.SaveWindow
	}
	if v1.TouchMode != nil {
		cfg.TouchMode = *v1.TouchMode
	}
	if v1.RemoteDisplayMode != nil {
		cfg.RemoteDisplayMode = *v1.RemoteDisplayMode
	}
	if v1.AutoServer != nil {
		cfg.AutoServer = *v1.AutoServer
	}
	if v1.AutoWebTally != nil {
		cfg.AutoWebTally = *v1.AutoWebTally
	}
	if v1.AutoVmix != nil {
		cfg.AutoVmix = *v1.AutoVmix
	}
	if v1.AutoObs != nil {
		cfg.AutoObs = *v1.AutoObs
	}
	if v1.AutoAtem != nil {
		cfg.AutoAtem = *v1.AutoAtem
	}
	if v1.AutoRoland != nil {
		cfg.AutoRoland = *v1.AutoRoland
	}
	if v1.AutoTsl != nil {
		cfg.AutoTsl = *v1.AutoTsl
	}
	if v1.AutoOsc != nil {
		cfg.AutoOsc = *v1.AutoOsc
	}
	if v1.AutoSerial != nil {
		cfg.AutoSerial = *v1.AutoSerial
	}

	if v1.RemoteDisplayTarget != "" {
		cfg.RemoteDisplayTarget = v1.RemoteDisplayTarget
	}
	if v1.RemoteDisplayModeVal != nil {
		cfg.RemoteDisplayModeVal = *v1.RemoteDisplayModeVal
	}
	if len(v1.RemoteDisplayDisplayModes) > 0 {
		cfg.RemoteDisplayDisplayModes = make([]int, MaxTallyRows)
		copy(cfg.RemoteDisplayDisplayModes, v1.RemoteDisplayDisplayModes)
	} else if v1.RemoteDisplayModeVal != nil {
		cfg.RemoteDisplayDisplayModes = make([]int, MaxTallyRows)
		if cfg.RemoteDisplayTarget == "ALL" {
			for i := range cfg.RemoteDisplayDisplayModes {
				cfg.RemoteDisplayDisplayModes[i] = *v1.RemoteDisplayModeVal
			}
		} else if strings.HasPrefix(cfg.RemoteDisplayTarget, "Cam ") {
			if n, err := strconv.Atoi(strings.TrimPrefix(cfg.RemoteDisplayTarget, "Cam ")); err == nil && n >= 1 && n <= MaxTallyRows {
				cfg.RemoteDisplayDisplayModes[n-1] = *v1.RemoteDisplayModeVal
			}
		}
	}
	cfg.RemoteDisplayMsg = v1.RemoteDisplayMsg

	if v1.WindowState != "" {
		cfg.WindowState = v1.WindowState
	}
	if v1.WindowW > 0 {
		cfg.WindowW = v1.WindowW
	}
	if v1.WindowH > 0 {
		cfg.WindowH = v1.WindowH
	}
	if v1.SettingsW > 0 {
		cfg.SettingsW = v1.SettingsW
	}
	if v1.SettingsH > 0 {
		cfg.SettingsH = v1.SettingsH
	}
	if v1.RowCount > 0 {
		cfg.RowCount = v1.RowCount
	}
	if len(v1.Scenes) > 0 {
		cfg.Scenes = v1.Scenes
	}

	return cfg
}

func SaveAtomic(path string, cfg ConfigV2) error {
	cfg.Normalize()
	data, err := json.MarshalIndent(cfg, "", "    ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeAtomicBytes(path, data)
}

func writeAtomicBytes(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(tmpPath)
		return writeErr
	}
	if syncErr != nil {
		_ = os.Remove(tmpPath)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return closeErr
	}

	// Retry up to 3 times on Windows / Google Drive transient file lock
	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		renameErr = os.Rename(tmpPath, path)
		if renameErr == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = os.Remove(tmpPath)
	return renameErr
}
