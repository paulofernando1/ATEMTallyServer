package protocols

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"
)

// SerialTallyDriver drives USB hardware relays (LCUS) and Arduino serial shields at 115200 bps.
type SerialTallyDriver struct {
	Port     string
	BaudRate int
	Protocol string // "Arduino" or "USB_Relay"

	mu      sync.Mutex
	portH   serial.Port
	running bool
}

func NewSerialTallyDriver(portName string, baudRate int, protocol string) *SerialTallyDriver {
	if baudRate <= 0 {
		baudRate = 115200
	}
	if protocol != "USB_Relay" {
		protocol = "Arduino"
	}
	return &SerialTallyDriver{
		Port:     portName,
		BaudRate: baudRate,
		Protocol: protocol,
	}
}

func (s *SerialTallyDriver) Name() string { return "USB Serial & Relays" }

func (s *SerialTallyDriver) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func ListSerialPorts() []string {
	ports, err := serial.GetPortsList()
	if err != nil || len(ports) == 0 {
		return []string{"No Ports Found"}
	}
	return ports
}

func (s *SerialTallyDriver) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	mode := &serial.Mode{
		BaudRate: s.BaudRate,
		DataBits: 8,
		Parity:   serial.NoParity,
		StopBits: serial.OneStopBit,
	}
	p, err := serial.Open(s.Port, mode)
	if err != nil {
		return err
	}
	_ = p.SetReadTimeout(500 * time.Millisecond)
	s.portH = p
	s.running = true
	return nil
}

func (s *SerialTallyDriver) Stop(_ context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	if s.portH != nil {
		_ = s.portH.Close()
		s.portH = nil
	}
	return nil
}

func (s *SerialTallyDriver) SendTallyStates(items []TallyItem) {
	s.mu.Lock()
	if !s.running || s.portH == nil {
		s.mu.Unlock()
		return
	}
	p := s.portH
	proto := s.Protocol
	s.mu.Unlock()

	if proto == "USB_Relay" {
		limit := len(items)
		if limit > 8 {
			limit = 8
		}
		for i := 0; i < limit; i++ {
			it := items[i]
			ch := byte(it.Index + 1)
			var stateByte byte
			if it.Prog || it.Prev {
				stateByte = 0x01
			}
			checksum := byte((0xA0 + int(ch) + int(stateByte)) & 0xFF)
			_, _ = p.Write([]byte{0xA0, ch, stateByte, checksum})
		}
		return
	}

	tokens := make([]string, len(items))
	for i, it := range items {
		val := 0
		if it.Prog {
			val |= 1
		}
		if it.Prev {
			val |= 2
		}
		tokens[i] = strconv.Itoa(val)
	}
	line := fmt.Sprintf("TALLY:%s\n", strings.Join(tokens, ","))
	_, _ = p.Write([]byte(line))
}
