package protocols

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// VmixTallyClient connects to vMix over TCP port 8099 and subscribes to TALLY updates.
type VmixTallyClient struct {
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
}

func NewVmixTallyClient(host string, port int, onTallyUpdate func([]uint8)) *VmixTallyClient {
	if port <= 0 {
		port = 8099
	}
	return &VmixTallyClient{
		Host:          host,
		Port:          port,
		OnTallyUpdate: onTallyUpdate,
	}
}

func (v *VmixTallyClient) Name() string      { return "vMix Integration" }
func (v *VmixTallyClient) IsConnected() bool { return v.connected.Load() }

func (v *VmixTallyClient) IsRunning() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.running
}

func (v *VmixTallyClient) Start() {
	v.mu.Lock()
	if v.running {
		v.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	v.running = true
	v.lastFlags = nil
	v.connected.Store(false)
	v.mu.Unlock()

	v.wg.Add(1)
	go v.runLoop(ctx)
}

func (v *VmixTallyClient) Stop(ctx context.Context) error {
	v.mu.Lock()
	if !v.running {
		v.mu.Unlock()
		return nil
	}
	v.running = false
	v.connected.Store(false)
	cancel := v.cancel
	conn := v.conn
	v.cancel = nil
	v.conn = nil
	v.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}

	done := make(chan struct{})
	go func() {
		v.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (v *VmixTallyClient) processLine(line string) {
	if !strings.HasPrefix(line, "TALLY OK") {
		return
	}
	tallyData := strings.TrimSpace(strings.TrimPrefix(line, "TALLY OK "))
	flags := make([]uint8, 41)
	limit := len(tallyData)
	if limit > 41 {
		limit = 41
	}
	for i := 0; i < limit; i++ {
		switch tallyData[i] {
		case '1':
			flags[i] = 1
		case '2':
			flags[i] = 2
		}
	}
	if !bytes.Equal(flags, v.lastFlags) {
		v.lastFlags = flags
		if v.OnTallyUpdate != nil {
			v.OnTallyUpdate(flags)
		}
	}
}

func (v *VmixTallyClient) runLoop(ctx context.Context) {
	defer v.wg.Done()

	addrStr := net.JoinHostPort(v.Host, fmt.Sprintf("%d", v.Port))
	buf := make([]byte, 4096)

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
			v.mu.Lock()
			if !v.running {
				v.mu.Unlock()
				_ = conn.Close()
				return
			}
			v.conn = conn
			v.mu.Unlock()

			v.connected.Store(true)
			v.lastFlags = nil

			_, writeErr := conn.Write([]byte("SUBSCRIBE TALLY\r\n"))
			if writeErr == nil {
				lastActivity := time.Now()
				lastKeepalive := lastActivity
				var acc strings.Builder

				for ctx.Err() == nil {
					_ = conn.SetReadDeadline(time.Now().Add(1 * time.Second))
					n, rerr := conn.Read(buf)
					if n > 0 {
						lastActivity = time.Now()
						acc.Write(buf[:n])
						s := acc.String()
						for {
							idx := strings.Index(s, "\r\n")
							if idx == -1 {
								break
							}
							line := s[:idx]
							s = s[idx+2:]
							v.processLine(line)
						}
						acc.Reset()
						acc.WriteString(s)
					}
					if rerr != nil {
						if ne, ok := rerr.(net.Error); ok && ne.Timeout() {
							now := time.Now()
							if now.Sub(lastActivity) >= 20*time.Second {
								break
							}
							if now.Sub(lastKeepalive) >= 10*time.Second {
								if _, werr := conn.Write([]byte("TALLY\r\n")); werr != nil {
									break
								}
								lastKeepalive = now
							}
							continue
						}
						break
					}
				}
			}

			v.connected.Store(false)
			v.mu.Lock()
			if v.conn == conn {
				v.conn = nil
			}
			v.mu.Unlock()
			_ = conn.Close()
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
