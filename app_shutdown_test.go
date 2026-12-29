package main

import (
	"fmt"
	"net"
	"path/filepath"
	"testing"
	"time"

	"atemtallyserver/internal/config"
	"atemtallyserver/internal/protocols"

	"github.com/gorilla/websocket"
)

func getFreeUDPPort(t *testing.T) int {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()
	return port
}

func getFreeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestShutdownAllVerifiesAllServersClosedAndPortsFreed(t *testing.T) {
	udpTallyPort := getFreeUDPPort(t)
	webTCPPort := getFreeTCPPort(t)
	oscListenPort := getFreeUDPPort(t)
	oscTargetPort := getFreeUDPPort(t)
	tslPort := getFreeUDPPort(t)

	cfg := config.DefaultConfig()
	cfg.ServerPort = udpTallyPort
	cfg.WebPort = webTCPPort
	cfg.SaveOnExit = true

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	app := NewApp(cfgPath, cfg, false)

	if errMsg := app.ToggleServer(udpTallyPort); errMsg != "" {
		t.Fatalf("ToggleServer failed: %s", errMsg)
	}
	if errMsg := app.ToggleWebServer(webTCPPort); errMsg != "" {
		t.Fatalf("ToggleWebServer failed: %s", errMsg)
	}
	if errMsg := app.ToggleTsl("127.0.0.1", tslPort); errMsg != "" {
		t.Fatalf("ToggleTsl failed: %s", errMsg)
	}
	if errMsg := app.ToggleOsc("127.0.0.1", oscTargetPort, oscListenPort); errMsg != "" {
		t.Fatalf("ToggleOsc failed: %s", errMsg)
	}

	// Start client drivers pointing to unreachable local closed ports (reconnect loops active)
	closedTCP := getFreeTCPPort(t)
	_ = app.ToggleVmix("127.0.0.1", closedTCP)
	_ = app.ToggleRoland("127.0.0.1", closedTCP)
	_ = app.ToggleObs("127.0.0.1", closedTCP, "", "Auto")
	_ = app.ToggleAtem("127.0.0.1")

	// Open an active WebSocket connection against WebTallyServer to prove hijack cleanup
	wsConn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/ws", webTCPPort), nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer wsConn.Close()

	report := app.ShutdownAll(3 * time.Second)
	if !report.AllStopped {
		t.Fatalf("expected AllStopped=true, got report: %+v", report)
	}

	// Verify every service explicitly reports IsRunning() == false
	if app.tallyServer.IsRunning() || app.webServer.IsRunning() {
		t.Fatal("tallyServer or webServer still running after ShutdownAll")
	}
	for _, svc := range []protocols.Service{app.vmixClient, app.rolandClient, app.obsClient, app.atemClient, app.tslSender, app.oscBridge} {
		if svc != nil && svc.IsRunning() {
			t.Fatalf("service %s still running after ShutdownAll", svc.Name())
		}
	}

	// Verify all bound ports are immediately available again
	udpRebind, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", udpTallyPort))
	if err != nil {
		t.Fatalf("UDP tally port %d still bound after ShutdownAll: %v", udpTallyPort, err)
	}
	_ = udpRebind.Close()

	oscRebind, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", oscListenPort))
	if err != nil {
		t.Fatalf("UDP OSC port %d still bound after ShutdownAll: %v", oscListenPort, err)
	}
	_ = oscRebind.Close()

	tcpRebind, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", webTCPPort))
	if err != nil {
		t.Fatalf("TCP Web Tally port %d still bound after ShutdownAll: %v", webTCPPort, err)
	}
	_ = tcpRebind.Close()
}
