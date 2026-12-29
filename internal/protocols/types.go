package protocols

import "context"

// Service defines the lifecycle contract every protocol driver and server must satisfy.
type Service interface {
	Name() string
	Stop(ctx context.Context) error
	IsRunning() bool
}

// TallyItem represents a single camera's state for output bridges (TSL, OSC, Serial, Web).
type TallyItem struct {
	Index int    `json:"index"`
	Label string `json:"label"`
	Flag  uint8  `json:"flag"`
	Prog  bool   `json:"prog"`
	Prev  bool   `json:"prev"`
	Att   bool   `json:"att"`
	Led2R bool   `json:"led2_r"`
	Led2G bool   `json:"led2_g"`
	Led2B bool   `json:"led2_b"`
}

// HardwareClientInfo describes an ESP8266/ESP32 tally unit connected via UDP 9910.
type HardwareClientInfo struct {
	IP            string `json:"ip"`
	Port          int    `json:"port"`
	TallyID       int    `json:"tally_id"`
	IsConnected   bool   `json:"is_connected"`
	IsInitialized bool   `json:"is_initialized"`
}

// RepeaterSubClient describes a downstream tally unit reported via a repeater Clnt packet.
type RepeaterSubClient struct {
	ParentIP string `json:"parent_ip"`
	IP       string `json:"ip"`
	Role     int    `json:"role"`
}

// WebClientInfo describes an active WebSocket mobile tally client.
type WebClientInfo struct {
	SID    string `json:"sid"`
	CamIdx int    `json:"cam_idx"`
}

// ShutdownItemResult records the outcome of stopping a single service during app exit.
type ShutdownItemResult struct {
	Name     string `json:"name"`
	WasActive bool  `json:"was_active"`
	Stopped  bool   `json:"stopped"`
	Error    string `json:"error,omitempty"`
}

// ShutdownReport summarizes whether all active servers and clients were cleanly closed.
type ShutdownReport struct {
	AllStopped bool                 `json:"all_stopped"`
	DurationMs int64                `json:"duration_ms"`
	Services   []ShutdownItemResult `json:"services"`
}
