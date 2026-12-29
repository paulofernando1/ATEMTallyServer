package protocols

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// AtemHardwareClient connects to a physical Blackmagic ATEM switcher over UDP 9910.
type AtemHardwareClient struct {
	Host          string
	Port          int
	OnTallyUpdate func(flags []uint8)

	mu            sync.Mutex
	running       bool
	connected     atomic.Bool
	cancel        context.CancelFunc
	conn          net.Conn
	wg            sync.WaitGroup
	sessionID     uint16
	localPacketID uint16
	lastRemoteID  uint16
	lastRecv      time.Time
	lastSend      time.Time
	lastFlags     []uint8
}

func NewAtemHardwareClient(host string, port int, onTallyUpdate func([]uint8)) *AtemHardwareClient {
	if port <= 0 {
		port = 9910
	}
	return &AtemHardwareClient{
		Host:          host,
		Port:          port,
		OnTallyUpdate: onTallyUpdate,
	}
}

func (a *AtemHardwareClient) Name() string      { return "ATEM Switcher" }
func (a *AtemHardwareClient) IsConnected() bool { return a.connected.Load() }

func (a *AtemHardwareClient) IsRunning() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running
}

func (a *AtemHardwareClient) Start() {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.running = true
	a.lastFlags = nil
	a.connected.Store(false)
	a.mu.Unlock()

	a.wg.Add(1)
	go a.runLoop(ctx)
}

func (a *AtemHardwareClient) Stop(ctx context.Context) error {
	a.mu.Lock()
	if !a.running {
		a.mu.Unlock()
		return nil
	}
	a.running = false
	a.connected.Store(false)
	cancel := a.cancel
	conn := a.conn
	a.cancel = nil
	a.conn = nil
	a.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}

	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *AtemHardwareClient) createHeader(flags byte, length int, remotePacketID uint16) [12]byte {
	var h [12]byte
	h[0] = flags | byte((length>>8)&0b00000111)
	h[1] = byte(length & 0xFF)
	h[2] = byte((a.sessionID >> 8) & 0xFF)
	h[3] = byte(a.sessionID & 0xFF)
	h[4] = byte((remotePacketID >> 8) & 0xFF)
	h[5] = byte(remotePacketID & 0xFF)
	if (flags&TallyFlagAckRequest) != 0 && (flags&TallyFlagHello) == 0 {
		a.localPacketID++
		h[10] = byte((a.localPacketID >> 8) & 0xFF)
		h[11] = byte(a.localPacketID & 0xFF)
	}
	return h
}

func (a *AtemHardwareClient) sendAck(conn net.Conn, remotePacketID uint16) {
	hdr := a.createHeader(TallyFlagAck, 12, remotePacketID)
	if _, err := conn.Write(hdr[:]); err == nil {
		a.lastSend = time.Now()
	}
}

func (a *AtemHardwareClient) sendHello(conn net.Conn) {
	var buf [20]byte
	hdr := a.createHeader(TallyFlagHello, 20, 0)
	copy(buf[0:12], hdr[:])
	buf[12] = 0x01
	buf[13] = 0x00
	if _, err := conn.Write(buf[:]); err == nil {
		a.lastSend = time.Now()
	}
}

func (a *AtemHardwareClient) parseCommands(payload []byte) {
	ptr := 0
	totalLen := len(payload)
	for ptr+8 <= totalLen {
		cmdLen := int(binary.BigEndian.Uint16(payload[ptr : ptr+2]))
		if cmdLen < 8 || ptr+cmdLen > totalLen {
			break
		}
		cmdName := string(payload[ptr+4 : ptr+8])
		if cmdName == "TlIn" && ptr+10 <= totalLen {
			srcCount := int(binary.BigEndian.Uint16(payload[ptr+8 : ptr+10]))
			if srcCount > 41 {
				srcCount = 41
			}
			flags := make([]uint8, srcCount)
			for i := 0; i < srcCount; i++ {
				if ptr+10+i < ptr+cmdLen {
					rawFlag := payload[ptr+10+i]
					var f uint8
					if (rawFlag & 0x01) != 0 {
						f |= 1
					}
					if (rawFlag & 0x02) != 0 {
						f |= 2
					}
					flags[i] = f
				}
			}
			if len(flags) > 0 && !bytes.Equal(flags, a.lastFlags) {
				a.lastFlags = flags
				if a.OnTallyUpdate != nil {
					a.OnTallyUpdate(flags)
				}
			}
		}
		ptr += cmdLen
	}
}

func (a *AtemHardwareClient) runLoop(ctx context.Context) {
	defer a.wg.Done()

	buf := make([]byte, 2048)
	addrStr := net.JoinHostPort(a.Host, fmt.Sprintf("%d", a.Port))

	for {
		if ctx.Err() != nil {
			return
		}

		dialer := net.Dialer{Timeout: 2 * time.Second}
		conn, err := dialer.DialContext(ctx, "udp", addrStr)
		if err == nil {
			if udpConn, ok := conn.(*net.UDPConn); ok {
				_ = udpConn.SetReadBuffer(65536)
			}
			a.mu.Lock()
			if !a.running {
				a.mu.Unlock()
				_ = conn.Close()
				return
			}
			a.conn = conn
			a.mu.Unlock()

			a.sessionID = 0
			a.localPacketID = 0
			a.lastRemoteID = 0
			a.connected.Store(false)

			a.sendHello(conn)
			helloStart := time.Now()
			a.lastRecv = time.Now()

			for ctx.Err() == nil {
				_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
				n, rerr := conn.Read(buf)
				now := time.Now()

				if rerr == nil && n >= 12 {
					a.lastRecv = now
					flags := buf[0] & 0b11111000
					pktLen := (int(buf[0]&0b00000111) << 8) | int(buf[1])
					if pktLen > n {
						pktLen = n
					}
					remoteSession := binary.BigEndian.Uint16(buf[2:4])
					remotePktID := binary.BigEndian.Uint16(buf[10:12])

					if (flags & TallyFlagHello) != 0 {
						a.sessionID = remoteSession
						a.connected.Store(true)
						a.sendAck(conn, 0)
					} else if a.connected.Load() {
						if remotePktID > 0 {
							a.lastRemoteID = remotePktID
						}
						if (flags & TallyFlagAckRequest) != 0 {
							a.sendAck(conn, remotePktID)
						}
						if pktLen > 12 {
							a.parseCommands(buf[12:pktLen])
						}
					}
				}

				if !a.connected.Load() && now.Sub(helloStart) > 2*time.Second {
					a.sendHello(conn)
					helloStart = now
				}
				if a.connected.Load() {
					if now.Sub(a.lastSend) >= time.Second {
						a.sendAck(conn, a.lastRemoteID)
					}
					if now.Sub(a.lastRecv) > 5*time.Second {
						a.connected.Store(false)
						break
					}
				}
			}

			a.connected.Store(false)
			a.mu.Lock()
			if a.conn == conn {
				a.conn = nil
			}
			a.mu.Unlock()
			_ = conn.Close()
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
