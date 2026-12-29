package protocols

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
)

// OscTallyBridge implements bidirectional Open Sound Control (OSC 1.1) over UDP.
type OscTallyBridge struct {
	TargetHost   string
	TargetPort   int
	ListenPort   int
	OnOscTrigger func(address string, args []any)

	mu         sync.Mutex
	sendConn   *net.UDPConn
	targetAddr *net.UDPAddr
	recvConn   net.PacketConn
	running    bool
	cancel     context.CancelFunc
	wg         sync.WaitGroup
}

func NewOscTallyBridge(targetHost string, targetPort, listenPort int, onTrigger func(string, []any)) *OscTallyBridge {
	if strings.TrimSpace(targetHost) == "" {
		targetHost = "255.255.255.255"
	}
	if targetPort <= 0 {
		targetPort = 9000
	}
	if listenPort <= 0 {
		listenPort = 8000
	}
	return &OscTallyBridge{
		TargetHost:   targetHost,
		TargetPort:   targetPort,
		ListenPort:   listenPort,
		OnOscTrigger: onTrigger,
	}
}

func (o *OscTallyBridge) Name() string { return "OSC Universal Bridge" }

func (o *OscTallyBridge) IsRunning() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.running
}

func pad4Bytes(b []byte) []byte {
	rem := len(b) % 4
	if rem == 0 {
		return b
	}
	pad := 4 - rem
	out := make([]byte, len(b)+pad)
	copy(out, b)
	return out
}

// EncodeOscMessage encodes an OSC address and int/float/string arguments to binary OSC bytes.
func EncodeOscMessage(address string, args ...any) []byte {
	addrBytes := pad4Bytes(append([]byte(address), 0))
	var tags strings.Builder
	tags.WriteByte(',')
	var payload bytes.Buffer

	for _, a := range args {
		switch v := a.(type) {
		case int:
			tags.WriteByte('i')
			_ = binary.Write(&payload, binary.BigEndian, int32(v))
		case int32:
			tags.WriteByte('i')
			_ = binary.Write(&payload, binary.BigEndian, v)
		case float32:
			tags.WriteByte('f')
			_ = binary.Write(&payload, binary.BigEndian, v)
		case float64:
			tags.WriteByte('f')
			_ = binary.Write(&payload, binary.BigEndian, float32(v))
		case string:
			tags.WriteByte('s')
			payload.Write(pad4Bytes(append([]byte(v), 0)))
		}
	}

	tagBytes := pad4Bytes(append([]byte(tags.String()), 0))
	out := make([]byte, 0, len(addrBytes)+len(tagBytes)+payload.Len())
	out = append(out, addrBytes...)
	out = append(out, tagBytes...)
	out = append(out, payload.Bytes()...)
	return out
}

// DecodeOscMessage decodes a binary OSC 1.1 packet into (address, args).
func DecodeOscMessage(data []byte) (string, []any) {
	addrEnd := bytes.IndexByte(data, 0)
	if addrEnd == -1 {
		return "", nil
	}
	address := string(data[:addrEnd])
	ptr := (addrEnd + 4) &^ 0x03
	if ptr >= len(data) || data[ptr] != ',' {
		return address, nil
	}
	tagsEnd := bytes.IndexByte(data[ptr:], 0)
	if tagsEnd == -1 {
		return address, nil
	}
	tags := string(data[ptr+1 : ptr+tagsEnd])
	ptr = (ptr + tagsEnd + 4) &^ 0x03

	var args []any
	for i := 0; i < len(tags); i++ {
		switch tags[i] {
		case 'i':
			if ptr+4 <= len(data) {
				val := int32(binary.BigEndian.Uint32(data[ptr : ptr+4]))
				args = append(args, int(val))
				ptr += 4
			}
		case 'f':
			if ptr+4 <= len(data) {
				bits := binary.BigEndian.Uint32(data[ptr : ptr+4])
				args = append(args, float64(math.Float32frombits(bits)))
				ptr += 4
			}
		case 's':
			if ptr < len(data) {
				sEnd := bytes.IndexByte(data[ptr:], 0)
				if sEnd != -1 {
					args = append(args, string(data[ptr:ptr+sEnd]))
					ptr = (ptr + sEnd + 4) &^ 0x03
				}
			}
		case 'T':
			args = append(args, 1)
		case 'F':
			args = append(args, 0)
		}
	}
	return address, args
}

func (o *OscTallyBridge) Start() error {
	o.mu.Lock()
	if o.running {
		o.mu.Unlock()
		return nil
	}

	targetAddr, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(o.TargetHost, fmt.Sprintf("%d", o.TargetPort)))
	if err != nil {
		o.mu.Unlock()
		return err
	}
	sendConn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		o.mu.Unlock()
		return err
	}
	recvConn, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", o.ListenPort))
	if err != nil {
		_ = sendConn.Close()
		o.mu.Unlock()
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	o.sendConn = sendConn
	o.targetAddr = targetAddr
	o.recvConn = recvConn
	o.cancel = cancel
	o.running = true
	o.mu.Unlock()

	o.wg.Add(1)
	go o.listenLoop(ctx, recvConn)
	return nil
}

func (o *OscTallyBridge) Stop(ctx context.Context) error {
	o.mu.Lock()
	if !o.running {
		o.mu.Unlock()
		return nil
	}
	o.running = false
	cancel := o.cancel
	sendConn := o.sendConn
	recvConn := o.recvConn
	o.cancel = nil
	o.sendConn = nil
	o.recvConn = nil
	o.targetAddr = nil
	o.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if sendConn != nil {
		_ = sendConn.Close()
	}
	if recvConn != nil {
		_ = recvConn.Close()
	}

	done := make(chan struct{})
	go func() {
		o.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (o *OscTallyBridge) SendBulkTally(items []TallyItem) {
	o.mu.Lock()
	if !o.running || o.sendConn == nil || o.targetAddr == nil {
		o.mu.Unlock()
		return
	}
	conn := o.sendConn
	target := o.targetAddr
	o.mu.Unlock()

	for _, it := range items {
		pVal := 0
		if it.Prog {
			pVal = 1
		}
		vVal := 0
		if it.Prev {
			vVal = 1
		}
		msgP := EncodeOscMessage(fmt.Sprintf("/tally/%d/program", it.Index+1), pVal)
		msgV := EncodeOscMessage(fmt.Sprintf("/tally/%d/preview", it.Index+1), vVal)
		_, _ = conn.WriteToUDP(msgP, target)
		_, _ = conn.WriteToUDP(msgV, target)
	}
}

func (o *OscTallyBridge) listenLoop(ctx context.Context, recvConn net.PacketConn) {
	defer o.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, _, err := recvConn.ReadFrom(buf)
		if err != nil {
			return
		}
		if ctx.Err() != nil {
			return
		}
		addr, args := DecodeOscMessage(buf[:n])
		if addr != "" && o.OnOscTrigger != nil {
			o.OnOscTrigger(addr, args)
		}
	}
}
