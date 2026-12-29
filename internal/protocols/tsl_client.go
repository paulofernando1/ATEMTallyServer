package protocols

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"

	"golang.org/x/text/unicode/norm"
)

// TslUmdSender broadcasts TSL UMD v3.1 18-byte records over UDP (default port 8900).
type TslUmdSender struct {
	Host string
	Port int

	mu      sync.Mutex
	conn    *net.UDPConn
	target  *net.UDPAddr
	running bool
}

func NewTslUmdSender(host string, port int) *TslUmdSender {
	if strings.TrimSpace(host) == "" {
		host = "255.255.255.255"
	}
	if port <= 0 {
		port = 8900
	}
	return &TslUmdSender{
		Host: host,
		Port: port,
	}
}

func (t *TslUmdSender) Name() string { return "TSL UMD 3.1" }

func (t *TslUmdSender) IsRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

func (t *TslUmdSender) Start() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running {
		return nil
	}
	raddr, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(t.Host, fmt.Sprintf("%d", t.Port)))
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return err
	}
	t.conn = conn
	t.target = raddr
	t.running = true
	return nil
}

func (t *TslUmdSender) Stop(_ context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.running = false
	if t.conn != nil {
		_ = t.conn.Close()
		t.conn = nil
	}
	t.target = nil
	return nil
}

// CreateTslRecord constructs an 18-byte TSL UMD v3.1 record with NFKD ASCII normalization.
func CreateTslRecord(camIndex int, label string, isProg, isPrev, isAux, isBlue bool) [18]byte {
	var rec [18]byte
	rec[0] = byte(0x80 | (camIndex & 0x7F))

	raw := label
	if raw == "" {
		raw = fmt.Sprintf("CAM %d", camIndex+1)
	}
	nfkd := norm.NFKD.String(raw)
	var sb strings.Builder
	sb.Grow(16)
	for i := 0; i < len(nfkd); i++ {
		if nfkd[i] < 128 {
			sb.WriteByte(nfkd[i])
		}
	}
	clean := sb.String()
	if clean == "" {
		clean = fmt.Sprintf("CAM %d", camIndex+1)
	}
	for i := 1; i <= 16; i++ {
		rec[i] = ' '
	}
	for i := 0; i < len(clean) && i < 16; i++ {
		rec[1+i] = clean[i]
	}

	var ctrl byte = 0x30
	if isProg {
		ctrl |= 0x01
	}
	if isPrev {
		ctrl |= 0x02
	}
	if isAux {
		ctrl |= 0x04
	}
	if isBlue {
		ctrl |= 0x08
	}
	rec[17] = ctrl
	return rec
}

func (t *TslUmdSender) SendBulkTally(items []TallyItem) {
	t.mu.Lock()
	if !t.running || t.conn == nil || t.target == nil || len(items) == 0 {
		t.mu.Unlock()
		return
	}
	conn := t.conn
	target := t.target
	t.mu.Unlock()

	buf := make([]byte, 0, len(items)*18)
	for _, it := range items {
		rec := CreateTslRecord(it.Index, it.Label, it.Prog, it.Prev, it.Att, false)
		buf = append(buf, rec[:]...)
	}
	_, _ = conn.WriteToUDP(buf, target)
}
