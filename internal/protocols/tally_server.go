package protocols

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/rand"
	"net"
	"sync"
	"time"
)

const (
	TallyFlagAck           byte = 0b10000000
	TallyFlagResendRequest byte = 0b01000000
	TallyFlagResentPackage byte = 0b00100000
	TallyFlagHello         byte = 0b00010000
	TallyFlagAckRequest    byte = 0b00001000

	TallyConnRequest  byte = 1
	TallyConnAccepted byte = 2
	TallyConnRejected byte = 3
	TallyConnLost     byte = 4

	MaxTallyFlags      = 128
	TallyBufferLength  = 256
	KeepAliveInterval  = 1500 * time.Millisecond
	ClientTimeout      = 4 * time.Second
	RetransmitInterval = 250 * time.Millisecond
)

type tallyClient struct {
	ip                    string
	port                  int
	addr                  *net.UDPAddr
	isConnected           bool
	isInitialized         bool
	sessionID             uint16
	localPacketIDCounter  uint16
	lastRecv              time.Time
	lastSend              time.Time
	lastAckedID           uint16
	lastRemotePacketID    uint16
	tallyID               int
}

type udpPacket struct {
	data []byte
	addr *net.UDPAddr
}

// TallyServer implements the ATEM binary UDP protocol (port 9910) for ESP8266/ESP32 tally lamps and repeaters.
type TallyServer struct {
	Port               int
	MaxClients         int
	OnClientUpdate     func()
	OnRepeaterDetected func(repeaterIP string)

	mu              sync.RWMutex
	conn            net.PacketConn
	running         bool
	cancel          context.CancelFunc
	wg              sync.WaitGroup
	sourcesCount    int
	flags           [MaxTallyFlags]byte
	flagsChanged    bool
	notifyCh        chan struct{}
	clientsSnapshot []HardwareClientInfo
	repSnapshot     []RepeaterSubClient
}

func NewTallyServer(port int, maxClients int, onClientUpdate func(), onRepeaterDetected func(string)) *TallyServer {
	if port <= 0 {
		port = 9910
	}
	if maxClients <= 0 {
		maxClients = 100
	}
	return &TallyServer{
		Port:               port,
		MaxClients:         maxClients,
		OnClientUpdate:     onClientUpdate,
		OnRepeaterDetected: onRepeaterDetected,
		sourcesCount:       120,
		notifyCh:           make(chan struct{}, 1),
	}
}

func (s *TallyServer) Name() string { return "ATEM Tally Server" }

func (s *TallyServer) IsRunning() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

func (s *TallyServer) SetTallySources(numSources int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if numSources > 0 && numSources <= MaxTallyFlags {
		s.sourcesCount = numSources
	}
}

func (s *TallyServer) SetTallyFlag(idx int, flag byte) {
	if idx < 0 || idx >= MaxTallyFlags {
		return
	}
	s.mu.Lock()
	changed := s.flags[idx] != flag
	if changed {
		s.flags[idx] = flag
		s.flagsChanged = true
	}
	s.mu.Unlock()
	if changed {
		s.signalFlagsChanged()
	}
}

// SetTallyFlagsBatch updates all flags atomically and triggers immediate UDP transmission if any byte changed.
func (s *TallyServer) SetTallyFlagsBatch(sourcesCount int, newFlags []byte) {
	s.mu.Lock()
	if sourcesCount > 0 && sourcesCount <= MaxTallyFlags {
		s.sourcesCount = sourcesCount
	}
	changed := false
	limit := len(newFlags)
	if limit > MaxTallyFlags {
		limit = MaxTallyFlags
	}
	for i := 0; i < limit; i++ {
		if s.flags[i] != newFlags[i] {
			s.flags[i] = newFlags[i]
			changed = true
		}
	}
	if changed {
		s.flagsChanged = true
	}
	s.mu.Unlock()
	if changed {
		s.signalFlagsChanged()
	}
}

func (s *TallyServer) signalFlagsChanged() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *TallyServer) SnapshotClients() ([]HardwareClientInfo, []RepeaterSubClient) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	hw := make([]HardwareClientInfo, len(s.clientsSnapshot))
	copy(hw, s.clientsSnapshot)
	rep := make([]RepeaterSubClient, len(s.repSnapshot))
	copy(rep, s.repSnapshot)
	return hw, rep
}

func (s *TallyServer) Start(port int) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	if port > 0 {
		s.Port = port
	}

	addr := fmt.Sprintf(":%d", s.Port)
	lc := net.ListenConfig{}
	conn, err := lc.ListenPacket(context.Background(), "udp4", addr)
	if err != nil {
		// Fallback to dual-stack udp if udp4 listen fails
		conn, err = lc.ListenPacket(context.Background(), "udp", addr)
		if err != nil {
			s.mu.Unlock()
			return err
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.conn = conn
	s.cancel = cancel
	s.running = true
	s.clientsSnapshot = nil
	s.repSnapshot = nil
	s.mu.Unlock()

	pktCh := make(chan udpPacket, 128)

	// Reader goroutine
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		buf := make([]byte, 2048)
		for {
			n, raddr, rerr := conn.ReadFrom(buf)
			if rerr != nil {
				return
			}
			uaddr, ok := raddr.(*net.UDPAddr)
			if !ok {
				continue
			}
			pktCopy := make([]byte, n)
			copy(pktCopy, buf[:n])
			select {
			case pktCh <- udpPacket{data: pktCopy, addr: uaddr}:
			case <-ctx.Done():
				return
			}
		}
	}()

	// Owner state-machine goroutine
	s.wg.Add(1)
	go s.runLoop(ctx, conn, pktCh)
	return nil
}

func (s *TallyServer) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	cancel := s.cancel
	conn := s.conn
	s.running = false
	s.conn = nil
	s.cancel = nil
	s.clientsSnapshot = nil
	s.repSnapshot = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *TallyServer) runLoop(ctx context.Context, conn net.PacketConn, pktCh <-chan udpPacket) {
	defer s.wg.Done()

	clients := make([]*tallyClient, 0, 16)
	repeaterClients := make(map[string][]RepeaterSubClient)
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	updateSnapshot := func(notifyUI bool) {
		hw := make([]HardwareClientInfo, 0, len(clients))
		for _, c := range clients {
			if c.isConnected {
				hw = append(hw, HardwareClientInfo{
					IP:            c.ip,
					Port:          c.port,
					TallyID:       c.tallyID,
					IsConnected:   c.isConnected,
					IsInitialized: c.isInitialized,
				})
			}
		}
		var reps []RepeaterSubClient
		for _, list := range repeaterClients {
			reps = append(reps, list...)
		}
		s.mu.Lock()
		s.clientsSnapshot = hw
		s.repSnapshot = reps
		s.mu.Unlock()
		if notifyUI && s.OnClientUpdate != nil {
			s.OnClientUpdate()
		}
	}

	resetClient := func(c *tallyClient) {
		c.isConnected = false
		c.isInitialized = false
		c.lastRecv = time.Time{}
		c.localPacketIDCounter = 0
		c.lastRemotePacketID = 0
		c.sessionID = 0
		delete(repeaterClients, c.ip)
		updateSnapshot(true)
	}

	getClient := func(uaddr *net.UDPAddr) *tallyClient {
		ip := uaddr.IP.String()
		port := uaddr.Port
		for _, c := range clients {
			if c.ip == ip && c.port == port {
				return c
			}
		}
		for _, c := range clients {
			if !c.isConnected && !c.isInitialized {
				c.ip = ip
				c.port = port
				c.addr = uaddr
				return c
			}
		}
		if len(clients) < s.MaxClients {
			c := &tallyClient{ip: ip, port: port, addr: uaddr, tallyID: -1}
			clients = append(clients, c)
			return c
		}
		return nil
	}

	createHeader := func(c *tallyClient, flags byte, length int, remotePacketID uint16, resendPacketID int) [12]byte {
		var h [12]byte
		h[0] = flags | byte((length>>8)&0b00000111)
		h[1] = byte(length & 0xFF)
		h[2] = byte((c.sessionID >> 8) & 0xFF)
		h[3] = byte(c.sessionID & 0xFF)
		h[4] = byte((remotePacketID >> 8) & 0xFF)
		h[5] = byte(remotePacketID & 0xFF)

		if (flags&TallyFlagAckRequest) != 0 && (flags&(TallyFlagResentPackage|TallyFlagResendRequest|TallyFlagHello)) == 0 {
			c.localPacketIDCounter++
			h[10] = byte((c.localPacketIDCounter >> 8) & 0xFF)
			h[11] = byte(c.localPacketIDCounter & 0xFF)
		}
		if resendPacketID >= 0 {
			h[10] = byte((resendPacketID >> 8) & 0xFF)
			h[11] = byte(resendPacketID & 0xFF)
		}
		return h
	}

	createTallyDataCmd := func(buf []byte) int {
		s.mu.RLock()
		srcCount := s.sourcesCount
		var localFlags [MaxTallyFlags]byte
		copy(localFlags[:], s.flags[:])
		s.mu.RUnlock()

		cmdOnlyLen := 10 + srcCount
		padding := (4 - (cmdOnlyLen % 4)) % 4
		totalCmdLen := cmdOnlyLen + padding

		buf[12] = byte((totalCmdLen >> 8) & 0xFF)
		buf[13] = byte(totalCmdLen & 0xFF)
		buf[14] = 0
		buf[15] = 0
		copy(buf[16:20], "TlIn")
		buf[20] = byte((srcCount >> 8) & 0xFF)
		buf[21] = byte(srcCount & 0xFF)
		copy(buf[22:22+srcCount], localFlags[:srcCount])
		for p := 0; p < padding; p++ {
			buf[22+srcCount+p] = 0
		}
		return totalCmdLen
	}

	sendBuffer := func(c *tallyClient, data []byte) {
		if _, err := conn.WriteTo(data, c.addr); err == nil {
			c.lastSend = time.Now()
		}
	}

	broadcastFlagsIfChanged := func() {
		s.mu.Lock()
		changed := s.flagsChanged
		s.flagsChanged = false
		s.mu.Unlock()
		if !changed {
			return
		}
		var buf [TallyBufferLength]byte
		cmdLen := 12 + createTallyDataCmd(buf[:])
		for _, c := range clients {
			if c.isInitialized {
				hdr := createHeader(c, TallyFlagAckRequest, cmdLen, 0, -1)
				copy(buf[0:12], hdr[:])
				sendBuffer(c, buf[:cmdLen])
			}
		}
	}

	processPacket := func(pkt udpPacket) {
		data := pkt.data
		packetSize := len(data)
		if packetSize < 12 {
			return
		}
		flags := data[0] & 0b11111000
		packetLen := (int(data[0]&0b00000111) << 8) + int(data[1])
		if packetSize < packetLen {
			return
		}

		c := getClient(pkt.addr)
		if c == nil {
			if (flags & TallyFlagHello) != 0 {
				dummy := &tallyClient{ip: pkt.addr.IP.String(), port: pkt.addr.Port, addr: pkt.addr}
				var buf [20]byte
				hdr := createHeader(dummy, TallyFlagHello, 20, 0, -1)
				copy(buf[0:12], hdr[:])
				buf[12] = TallyConnRejected
				_, _ = conn.WriteTo(buf[:], pkt.addr)
			}
			return
		}

		c.sessionID = binary.BigEndian.Uint16(data[2:4])
		remotePacketID := binary.BigEndian.Uint16(data[10:12])
		if remotePacketID > 0 {
			c.lastRemotePacketID = remotePacketID
		}
		c.lastRecv = time.Now()

		// Parse Repeater Client List (Clnt command)
		if packetSize >= 20 {
			ptr := 12
			for ptr+8 <= packetSize {
				cmdLen := int(binary.BigEndian.Uint16(data[ptr : ptr+2]))
				if cmdLen < 8 || ptr+cmdLen > packetSize {
					break
				}
				cmdName := string(data[ptr+4 : ptr+8])
				if cmdName == "Clnt" && ptr+10 <= ptr+cmdLen {
					count := int(data[ptr+9])
					subs := make([]RepeaterSubClient, 0, count)
					for i := 0; i < count; i++ {
						st := ptr + 10 + (i * 8)
						if st+5 <= ptr+cmdLen {
							ipStr := fmt.Sprintf("%d.%d.%d.%d", data[st], data[st+1], data[st+2], data[st+3])
							role := int(data[st+4])
							subs = append(subs, RepeaterSubClient{
								ParentIP: c.ip,
								IP:       ipStr,
								Role:     role,
							})
						}
					}
					repeaterClients[c.ip] = subs
					if s.OnRepeaterDetected != nil {
						s.OnRepeaterDetected(c.ip)
					}
					updateSnapshot(true)
				}
				ptr += cmdLen
			}
		}

		if (flags & TallyFlagHello) != 0 {
			c.sessionID = uint16(rng.Intn(32767) + 1)
			var buf [20]byte
			hdr := createHeader(c, TallyFlagHello, 20, 0, -1)
			copy(buf[0:12], hdr[:])
			buf[12] = TallyConnAccepted
			sendBuffer(c, buf[:])
			c.isConnected = true
			if len(data) >= 14 {
				c.tallyID = int(data[13])
			}
			updateSnapshot(false)
		} else if c.isInitialized {
			if (flags & TallyFlagAck) != 0 {
				c.lastAckedID = binary.BigEndian.Uint16(data[4:6])
			}
			if (flags & TallyFlagAckRequest) != 0 {
				hdr := createHeader(c, TallyFlagAck, 12, remotePacketID, -1)
				sendBuffer(c, hdr[:])
			}
			if (flags & TallyFlagResendRequest) != 0 {
				resendID := int((binary.BigEndian.Uint16(data[6:8]) + 1) & 0xFFFF)
				var buf [TallyBufferLength]byte
				cmdLen := 12 + createTallyDataCmd(buf[:])
				hdr := createHeader(c, TallyFlagResentPackage|TallyFlagAck|TallyFlagAckRequest, cmdLen, 0, resendID)
				copy(buf[0:12], hdr[:])
				sendBuffer(c, buf[:cmdLen])
			}
		} else if c.isConnected {
			if (flags & TallyFlagAck) != 0 {
				var buf [TallyBufferLength]byte
				cmdLen := 12 + createTallyDataCmd(buf[:])
				hdr := createHeader(c, TallyFlagAckRequest, cmdLen, 0, -1)
				copy(buf[0:12], hdr[:])
				sendBuffer(c, buf[:cmdLen])

				hdr2 := createHeader(c, TallyFlagAckRequest, 12, 0, -1)
				sendBuffer(c, hdr2[:])

				c.isInitialized = true
				updateSnapshot(true)
			} else {
				resetClient(c)
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case pkt := <-pktCh:
			processPacket(pkt)
			// Drain any queued packets before ticking
		drainLoop:
			for {
				select {
				case p := <-pktCh:
					processPacket(p)
				default:
					break drainLoop
				}
			}
			broadcastFlagsIfChanged()
		case <-s.notifyCh:
			broadcastFlagsIfChanged()
		case now := <-ticker.C:
			broadcastFlagsIfChanged()
			for _, c := range clients {
				if c.isInitialized {
					diff := c.localPacketIDCounter - c.lastAckedID
					unacked := diff > 0 && diff < 32768
					if unacked && now.Sub(c.lastSend) >= RetransmitInterval {
						var buf [TallyBufferLength]byte
						cmdLen := 12 + createTallyDataCmd(buf[:])
						hdr := createHeader(c, TallyFlagAckRequest, cmdLen, 0, -1)
						copy(buf[0:12], hdr[:])
						sendBuffer(c, buf[:cmdLen])
					} else if now.Sub(c.lastRecv) >= KeepAliveInterval && now.Sub(c.lastSend) >= KeepAliveInterval {
						hdr := createHeader(c, TallyFlagAckRequest, 12, 0, -1)
						sendBuffer(c, hdr[:])
					} else if now.Sub(c.lastRecv) >= ClientTimeout {
						resetClient(c)
					}
				} else if c.isConnected {
					if now.Sub(c.lastSend) >= KeepAliveInterval {
						var buf [20]byte
						hdr := createHeader(c, TallyFlagHello, 20, 0, -1)
						copy(buf[0:12], hdr[:])
						buf[12] = TallyConnAccepted
						sendBuffer(c, buf[:])
					} else if now.Sub(c.lastRecv) >= ClientTimeout {
						resetClient(c)
					}
				}
			}
		}
	}
}
