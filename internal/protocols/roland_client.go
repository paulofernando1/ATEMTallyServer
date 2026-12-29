package protocols

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// RolandTallyClient connects to Roland video switchers (V-1HD+, V-8HD, V-60HD, V-160HD, VR-6HD, VR-120HD) via TCP 8023.
type RolandTallyClient struct {
	Host          string
	Port          int
	OnTallyUpdate func(flags []uint8)

	mu        sync.Mutex
	running   bool
	connected atomic.Bool
	cancel    context.CancelFunc
	conn      net.Conn
	wg        sync.WaitGroup
	lastFlags []uint8
	pgmInput  int
	pvwInput  int
}

func NewRolandTallyClient(host string, port int, onTallyUpdate func([]uint8)) *RolandTallyClient {
	if port <= 0 {
		port = 8023
	}
	return &RolandTallyClient{
		Host:          host,
		Port:          port,
		OnTallyUpdate: onTallyUpdate,
	}
}

func (r *RolandTallyClient) Name() string      { return "Roland Switcher" }
func (r *RolandTallyClient) IsConnected() bool { return r.connected.Load() }

func (r *RolandTallyClient) IsRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

func (r *RolandTallyClient) Start() {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.running = true
	r.lastFlags = nil
	r.pgmInput = 0
	r.pvwInput = 0
	r.connected.Store(false)
	r.mu.Unlock()

	r.wg.Add(1)
	go r.runLoop(ctx)
}

func (r *RolandTallyClient) Stop(ctx context.Context) error {
	r.mu.Lock()
	if !r.running {
		r.mu.Unlock()
		return nil
	}
	r.running = false
	r.connected.Store(false)
	cancel := r.cancel
	conn := r.conn
	r.cancel = nil
	r.conn = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *RolandTallyClient) emitFlags(flags []uint8) {
	if !bytes.Equal(flags, r.lastFlags) {
		r.lastFlags = flags
		if r.OnTallyUpdate != nil {
			r.OnTallyUpdate(flags)
		}
	}
}

func (r *RolandTallyClient) parseMessage(msg string) {
	clean := strings.Trim(strings.TrimSpace(msg), "\x02\x03")
	flags := make([]uint8, 41)

	if strings.Contains(clean, "QPL:") || strings.Contains(clean, "QST:0,") {
		idx := strings.LastIndex(clean, ":")
		if idx >= 0 {
			parts := strings.Split(clean[idx+1:], ",")
			if len(parts) >= 2 {
				pgm, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
				pvw, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
				if err1 == nil && err2 == nil {
					r.pgmInput = pgm
					r.pvwInput = pvw
					if pgm-1 >= 0 && pgm-1 < 41 {
						flags[pgm-1] |= 1
					}
					if pvw-1 >= 0 && pvw-1 < 41 {
						flags[pvw-1] |= 2
					}
					r.emitFlags(flags)
				}
			}
		}
	} else if strings.Contains(clean, "QPG:") || strings.Contains(clean, "QPV:") {
		idx := strings.LastIndex(clean, ":")
		if idx >= 0 {
			firstPart := strings.Split(clean[idx+1:], ",")[0]
			if val, err := strconv.Atoi(strings.TrimSpace(firstPart)); err == nil {
				if strings.Contains(clean, "QPG:") {
					r.pgmInput = val
				} else {
					r.pvwInput = val
				}
				if r.pgmInput-1 >= 0 && r.pgmInput-1 < 41 {
					flags[r.pgmInput-1] |= 1
				}
				if r.pvwInput-1 >= 0 && r.pvwInput-1 < 41 {
					flags[r.pvwInput-1] |= 2
				}
				r.emitFlags(flags)
			}
		}
	} else if strings.Contains(clean, "TLY:") {
		idx := strings.Index(clean, "TLY:")
		parts := strings.Split(clean[idx+4:], ",")
		for i, p := range parts {
			if i >= 41 {
				break
			}
			if val, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
				flags[i] = uint8(val)
			}
		}
		r.emitFlags(flags)
	}
}

func (r *RolandTallyClient) runLoop(ctx context.Context) {
	defer r.wg.Done()

	addrStr := net.JoinHostPort(r.Host, fmt.Sprintf("%d", r.Port))
	buf := make([]byte, 1024)

	for {
		if ctx.Err() != nil {
			return
		}

		dialer := net.Dialer{Timeout: 2 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", addrStr)
		if err == nil {
			if tcpConn, ok := conn.(*net.TCPConn); ok {
				_ = tcpConn.SetNoDelay(true)
			}
			r.mu.Lock()
			if !r.running {
				r.mu.Unlock()
				_ = conn.Close()
				return
			}
			r.conn = conn
			r.mu.Unlock()

			r.connected.Store(true)
			r.lastFlags = nil

			for _, cmd := range [][]byte{[]byte("\x02QPL\x03\r\n"), []byte("\x02QST:0\x03\r\n"), []byte("QPL\r\n")} {
				_, _ = conn.Write(cmd)
			}

			var acc strings.Builder
			lastPoll := time.Now()

			for ctx.Err() == nil {
				_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
				n, rerr := conn.Read(buf)
				if n > 0 {
					acc.Write(buf[:n])
					s := acc.String()
					for {
						idxEtx := strings.IndexByte(s, '\x03')
						idxCrlf := strings.Index(s, "\r\n")
						if idxEtx == -1 && idxCrlf == -1 {
							break
						}
						var msg string
						if idxEtx != -1 && (idxCrlf == -1 || idxEtx < idxCrlf) {
							msg = s[:idxEtx]
							s = s[idxEtx+1:]
						} else {
							msg = s[:idxCrlf]
							s = s[idxCrlf+2:]
						}
						r.parseMessage(msg)
					}
					acc.Reset()
					acc.WriteString(s)
				}
				if rerr != nil {
					if ne, ok := rerr.(net.Error); !ok || !ne.Timeout() {
						break
					}
				}
				if time.Since(lastPoll) >= 500*time.Millisecond {
					if _, werr := conn.Write([]byte("\x02QPL\x03\r\n")); werr != nil {
						break
					}
					lastPoll = time.Now()
				}
			}

			r.connected.Store(false)
			r.mu.Lock()
			if r.conn == conn {
				r.conn = nil
			}
			r.mu.Unlock()
			_ = conn.Close()
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
