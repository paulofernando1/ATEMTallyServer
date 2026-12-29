package protocols

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestCreateTslRecordNFKD(t *testing.T) {
	rec := CreateTslRecord(0, "Câmera 1", true, false, false, false)
	if rec[0] != 0x80 {
		t.Fatalf("expected address 0x80, got 0x%02x", rec[0])
	}
	label := string(rec[1:17])
	if label != "Camera 1        " {
		t.Fatalf("expected normalized 16-char label %q, got %q", "Camera 1        ", label)
	}
	if rec[17] != 0x31 {
		t.Fatalf("expected ctrl 0x31 (brightness max + prog), got 0x%02x", rec[17])
	}
}

func TestOscEncodeDecodeAndLoopback(t *testing.T) {
	pkt := EncodeOscMessage("/tally/2/program", 1, "Cam 2", float64(0.5))
	addr, args := DecodeOscMessage(pkt)
	if addr != "/tally/2/program" {
		t.Fatalf("unexpected address: %q", addr)
	}
	if len(args) != 3 || args[0] != 1 || args[1] != "Cam 2" {
		t.Fatalf("unexpected decoded args: %#v", args)
	}

	// Test OSC 1.1 'T'/'F' boolean tags
	boolPkt := append(pad4Bytes([]byte("/tally/1/program\x00")), pad4Bytes([]byte(",T\x00"))...)
	bAddr, bArgs := DecodeOscMessage(boolPkt)
	if bAddr != "/tally/1/program" || len(bArgs) != 1 || bArgs[0] != 1 {
		t.Fatalf("boolean tag decode failed: %q %#v", bAddr, bArgs)
	}

	// Loopback UDP test
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()

	gotCh := make(chan string, 1)
	bridge := NewOscTallyBridge("127.0.0.1", freePort, freePort, func(a string, _ []any) {
		gotCh <- a
	})
	if err := bridge.Start(); err != nil {
		t.Fatalf("OSC Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = bridge.Stop(ctx)
	}()

	bridge.SendBulkTally([]TallyItem{{Index: 0, Prog: true}})
	select {
	case got := <-gotCh:
		if got != "/tally/1/program" {
			t.Fatalf("unexpected loopback OSC address: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for OSC loopback message")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := bridge.Stop(ctx); err != nil {
		t.Fatalf("OSC Stop failed: %v", err)
	}
	if bridge.IsRunning() {
		t.Fatal("expected bridge IsRunning() == false after Stop")
	}
	// Verify port is immediately free
	rebind, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", freePort))
	if err != nil {
		t.Fatalf("port %d remained bound after Stop: %v", freePort, err)
	}
	_ = rebind.Close()
}

func TestTallyServerHandshakeTlInAndRepeater(t *testing.T) {
	// Pick an ephemeral UDP port
	tmpPC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := tmpPC.LocalAddr().(*net.UDPAddr).Port
	_ = tmpPC.Close()

	clientUpdated := make(chan struct{}, 8)
	repDetected := make(chan string, 4)

	srv := NewTallyServer(port, 20, func() {
		select {
		case clientUpdated <- struct{}{}:
		default:
		}
	}, func(ip string) {
		select {
		case repDetected <- ip:
		default:
		}
	})
	if err := srv.Start(port); err != nil {
		t.Fatalf("TallyServer.Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
	}()

	conn, err := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))

	// 1. Send HELLO from simulated ESP32 (tally_id = 2 -> Cam 3)
	hello := make([]byte, 20)
	hello[0] = TallyFlagHello
	hello[1] = 20
	hello[12] = TallyConnRequest
	hello[13] = 2
	if _, err := conn.Write(hello); err != nil {
		t.Fatal(err)
	}

	resp := make([]byte, 256)
	n, err := conn.Read(resp)
	if err != nil {
		t.Fatalf("failed reading HELLO response: %v", err)
	}
	if n < 20 || (resp[0]&TallyFlagHello) == 0 || resp[12] != TallyConnAccepted {
		t.Fatalf("unexpected HELLO response: len=%d b0=0x%02x b12=%d", n, resp[0], resp[12])
	}
	sessionHi, sessionLo := resp[2], resp[3]

	// 2. Send ACK to complete handshake
	ack := make([]byte, 12)
	ack[0] = TallyFlagAck
	ack[1] = 12
	ack[2] = sessionHi
	ack[3] = sessionLo
	if _, err := conn.Write(ack); err != nil {
		t.Fatal(err)
	}

	// Server immediately sends TlIn packet
	n, err = conn.Read(resp)
	if err != nil {
		t.Fatalf("failed reading initial TlIn: %v", err)
	}
	if n < 22 || !bytes.Equal(resp[16:20], []byte("TlIn")) {
		t.Fatalf("expected TlIn command in response, len=%d", n)
	}
	cmdLen := int(binary.BigEndian.Uint16(resp[12:14]))
	if cmdLen%4 != 0 {
		t.Fatalf("expected 4-byte aligned TlIn command, got cmdLen=%d", cmdLen)
	}
	srcCount := int(binary.BigEndian.Uint16(resp[20:22]))
	if srcCount != 120 {
		t.Fatalf("expected 120 tally sources, got %d", srcCount)
	}

	// 3. Update flags and verify immediate broadcast
	var flags [120]byte
	flags[2] = 0x01           // Cam 3 Program
	flags[41+2] = 6           // Remote Display mode 6 on Cam 3
	copy(flags[82:], "HELLO") // Remote message
	flags[106] = 5
	srv.SetTallyFlagsBatch(120, flags[:])

	// Drain until we see the updated TlIn (skip keepalive 12-byte packet if any)
	foundUpdated := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		rn, rerr := conn.Read(resp)
		if rerr != nil {
			break
		}
		if rn >= 129 && bytes.Equal(resp[16:20], []byte("TlIn")) && resp[22+2] == 0x01 && resp[22+41+2] == 6 && resp[22+106] == 5 {
			foundUpdated = true
			break
		}
	}
	if !foundUpdated {
		t.Fatal("did not receive updated TlIn packet with Program + RemoteDisplay + Msg flags")
	}

	// 4. Send repeater 'Clnt' command
	clntPkt := make([]byte, 12+18)
	clntPkt[0] = TallyFlagAck
	clntPkt[1] = byte(len(clntPkt))
	clntPkt[2] = sessionHi
	clntPkt[3] = sessionLo
	binary.BigEndian.PutUint16(clntPkt[12:14], 18)
	copy(clntPkt[16:20], "Clnt")
	clntPkt[21] = 1 // 1 sub-client
	clntPkt[22], clntPkt[23], clntPkt[24], clntPkt[25] = 192, 168, 1, 77
	clntPkt[26] = 4 // Cam 5
	if _, err := conn.Write(clntPkt); err != nil {
		t.Fatal(err)
	}

	select {
	case repIP := <-repDetected:
		if repIP != "127.0.0.1" {
			t.Fatalf("unexpected repeater IP: %s", repIP)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for repeater detection")
	}

	hw, reps := srv.SnapshotClients()
	if len(hw) != 1 || hw[0].TallyID != 2 || len(reps) != 1 || reps[0].IP != "192.168.1.77" || reps[0].Role != 4 {
		t.Fatalf("unexpected snapshot: hw=%+v reps=%+v", hw, reps)
	}

	// 5. Stop and verify UDP port released immediately
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Stop(ctx); err != nil {
		t.Fatalf("TallyServer.Stop failed: %v", err)
	}
	if srv.IsRunning() {
		t.Fatal("expected IsRunning() == false after Stop")
	}
	rebind, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatalf("UDP port %d remained bound after Stop: %v", port, err)
	}
	_ = rebind.Close()
}
