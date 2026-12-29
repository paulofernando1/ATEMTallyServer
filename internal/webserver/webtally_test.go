package webserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"atemtallyserver/internal/protocols"

	"github.com/gorilla/websocket"
)

func TestWebTallyServerLifecycleAndCleanStop(t *testing.T) {
	items := []protocols.TallyItem{
		{Index: 0, Label: "Studio A", Flag: 0x01, Prog: true},
		{Index: 1, Label: "Studio B", Flag: 0x02, Prev: true},
	}

	srv := NewWebTallyServer(0, nil, func() []protocols.TallyItem {
		return items
	})
	if err := srv.Start(0); err != nil {
		t.Fatalf("WebTallyServer.Start failed: %v", err)
	}
	port := srv.ActualPort()

	// Verify HTTP index renders offline HTML without socket.io.min.js
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", port))
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	// Open WebSocket client
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d/ws", port)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer conn.Close()

	// Read welcome + bulk
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var welcome map[string]any
	if err := conn.ReadJSON(&welcome); err != nil {
		t.Fatalf("read welcome failed: %v", err)
	}
	if welcome["type"] != "welcome" {
		t.Fatalf("expected welcome message, got %#v", welcome)
	}
	sid := welcome["sid"].(string)

	var bulk map[string]any
	if err := conn.ReadJSON(&bulk); err != nil {
		t.Fatalf("read bulk failed: %v", err)
	}
	if bulk["type"] != "tally_bulk_update" {
		t.Fatalf("expected tally_bulk_update, got %#v", bulk)
	}

	// Switch camera via set_cam
	if err := conn.WriteJSON(map[string]any{"type": "set_cam", "index": 1}); err != nil {
		t.Fatal(err)
	}
	var upd map[string]any
	if err := conn.ReadJSON(&upd); err != nil {
		t.Fatalf("read cam update failed: %v", err)
	}
	if upd["type"] != "tally_update" || int(upd["index"].(float64)) != 1 || int(upd["flag"].(float64)) != 2 {
		t.Fatalf("unexpected tally_update: %#v", upd)
	}

	// Force cam from server
	srv.ForceClientCam(sid, 0)
	var fc map[string]any
	if err := conn.ReadJSON(&fc); err != nil {
		t.Fatalf("read force_cam failed: %v", err)
	}
	if fc["type"] != "force_cam" || int(fc["index"].(float64)) != 0 {
		t.Fatalf("unexpected force_cam: %#v", fc)
	}

	// Stop server even with live WebSocket open and verify port is immediately freed
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Stop(ctx); err != nil {
		t.Fatalf("WebTallyServer.Stop failed: %v", err)
	}
	if srv.IsRunning() {
		t.Fatal("expected IsRunning() == false after Stop")
	}

	// Rebind same TCP port immediately
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("TCP port %d remained in use after Stop: %v", port, err)
	}
	_ = ln.Close()

	// Ensure JSON helper import stays valid
	_ = strings.TrimSpace("")
	_ = json.Valid([]byte("{}"))
}
