package sessiontest

import (
	"fmt"
	"net"
	"sync"
	"time"
)

type Stats struct {
	Challenges       int
	Logins           int
	Keep38           int
	Keep40Extra      int
	Keep40Type1      int
	Keep40Type3      int
	SuccessfulRounds int
	Logouts          int
}

type FakeServer struct {
	conn     *net.UDPConn
	scenario Scenario

	mu                  sync.Mutex
	stats               Stats
	awaitingAuth        bool
	online              bool
	heartbeatStage      int
	droppedChallenges   int
	shortLoginResponses int
	heartbeatFailures   int
	wrongSourceSent     bool
	errors              chan error
	done                chan struct{}
	closeOnce           sync.Once
}

func NewFakeServer(scenario Scenario) (*FakeServer, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		return nil, err
	}
	server := &FakeServer{
		conn:     conn,
		scenario: scenario,
		errors:   make(chan error, 32),
		done:     make(chan struct{}),
	}
	go server.serve()
	return server, nil
}

func (s *FakeServer) Addr() *net.UDPAddr {
	addr := s.conn.LocalAddr().(*net.UDPAddr)
	return &net.UDPAddr{IP: append(net.IP(nil), addr.IP...), Port: addr.Port}
}

func (s *FakeServer) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

func (s *FakeServer) Errors() <-chan error {
	return s.errors
}

func (s *FakeServer) Close() error {
	var err error
	s.closeOnce.Do(func() {
		err = s.conn.Close()
		<-s.done
	})
	return err
}

func (s *FakeServer) serve() {
	defer close(s.done)
	buffer := make([]byte, 2048)
	for {
		n, client, err := s.conn.ReadFromUDP(buffer)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			return
		}
		packet := append([]byte(nil), buffer[:n]...)
		if err := s.handle(packet, client); err != nil {
			select {
			case s.errors <- err:
			default:
			}
		}
	}
}

func (s *FakeServer) handle(packet []byte, client *net.UDPAddr) error {
	if len(packet) == 0 {
		return fmt.Errorf("received empty request")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch packet[0] {
	case 0x01:
		return s.handleChallenge(packet, client)
	case 0x03:
		return s.handleLogin(packet, client)
	case 0xff:
		return s.handleKeep38(packet, client)
	case 0x07:
		return s.handleKeep40(packet, client)
	case 0x06:
		return s.handleLogout(packet, client)
	default:
		return fmt.Errorf("unexpected request type 0x%02x", packet[0])
	}
}

func (s *FakeServer) handleChallenge(packet []byte, client *net.UDPAddr) error {
	if len(packet) != 20 {
		return fmt.Errorf("challenge request length = %d", len(packet))
	}
	s.stats.Challenges++
	s.awaitingAuth = true
	s.heartbeatStage = 0
	if s.droppedChallenges < s.scenario.DropInitialChallenges {
		s.droppedChallenges++
		return nil
	}
	response := make([]byte, 76)
	response[0] = 0x02
	response[1] = packet[1]
	response[2], response[3] = packet[2], packet[3]
	response[4] = byte(s.stats.Challenges)
	response[5], response[6], response[7] = 0x22, 0x33, 0x44
	copy(response[20:24], []byte{192, 0, 2, 10})
	if s.scenario.WrongSourceFirst && !s.wrongSourceSent {
		s.wrongSourceSent = true
		wrong, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		if err != nil {
			return err
		}
		_, _ = wrong.WriteToUDP(response, client)
		_ = wrong.Close()
		time.Sleep(time.Millisecond)
	}
	_, err := s.conn.WriteToUDP(response, client)
	return err
}

func (s *FakeServer) handleLogin(packet []byte, client *net.UDPAddr) error {
	if !s.awaitingAuth {
		return fmt.Errorf("login received before challenge")
	}
	if len(packet) < 334 {
		return fmt.Errorf("login request length = %d", len(packet))
	}
	s.stats.Logins++
	s.awaitingAuth = false
	if s.shortLoginResponses < s.scenario.ShortLoginResponses {
		s.shortLoginResponses++
		_, err := s.conn.WriteToUDP([]byte{0x04}, client)
		return err
	}
	if s.scenario.LoginRejectCode != 0 {
		response := []byte{0x05, 0x00, 0x00, 0x00, s.scenario.LoginRejectCode}
		_, err := s.conn.WriteToUDP(response, client)
		return err
	}
	response := make([]byte, 39)
	response[0] = 0x04
	for i := 23; i < 39; i++ {
		response[i] = byte(i - 22)
	}
	s.online = true
	_, err := s.conn.WriteToUDP(response, client)
	return err
}

func (s *FakeServer) handleKeep38(packet []byte, client *net.UDPAddr) error {
	if !s.online {
		return fmt.Errorf("heartbeat received before login")
	}
	if len(packet) != 38 {
		return fmt.Errorf("keep38 request length = %d", len(packet))
	}
	s.stats.Keep38++
	if s.stats.SuccessfulRounds >= s.scenario.FailHeartbeatsAfter && s.heartbeatFailures < s.scenario.HeartbeatFailures {
		s.heartbeatFailures++
		return nil
	}
	s.heartbeatStage = 1
	response := make([]byte, 30)
	response[0] = 0x07
	copy(response[12:16], []byte{192, 0, 2, 10})
	response[28], response[29] = 0xdc, 0x02
	_, err := s.conn.WriteToUDP(response, client)
	return err
}

func (s *FakeServer) handleKeep40(packet []byte, client *net.UDPAddr) error {
	if !s.online || s.heartbeatStage == 0 {
		return fmt.Errorf("keep40 received out of order")
	}
	if len(packet) != 40 {
		return fmt.Errorf("keep40 request length = %d", len(packet))
	}
	if packet[5] == 0x01 && packet[6] == 0x0f && packet[7] == 0x27 {
		s.stats.Keep40Extra++
		if s.scenario.IgnoreKeep40Extra {
			return nil
		}
		response := make([]byte, 40)
		response[0], response[1], response[2], response[5] = 0x07, packet[1], 0x28, 0x06
		_, err := s.conn.WriteToUDP(response, client)
		return err
	}
	if packet[5] == 0x01 {
		if s.heartbeatStage != 1 {
			return fmt.Errorf("keep40 type1 received out of order")
		}
		s.stats.Keep40Type1++
		s.heartbeatStage = 2
		response := make([]byte, 20)
		response[0], response[1], response[2], response[5] = 0x07, packet[1], 0x28, 0x02
		copy(response[16:20], []byte{5, 6, 7, 8})
		_, err := s.conn.WriteToUDP(response, client)
		return err
	}
	if packet[5] == 0x03 {
		if s.heartbeatStage != 2 {
			return fmt.Errorf("keep40 type3 received out of order")
		}
		s.stats.Keep40Type3++
		s.stats.SuccessfulRounds++
		s.heartbeatStage = 0
		response := []byte{0x07, packet[1], 0x28, 0x00, 0x0b, 0x04}
		_, err := s.conn.WriteToUDP(response, client)
		return err
	}
	return fmt.Errorf("unknown keep40 subtype")
}

func (s *FakeServer) handleLogout(packet []byte, client *net.UDPAddr) error {
	if !s.awaitingAuth || !s.online {
		return fmt.Errorf("logout received in invalid state")
	}
	if len(packet) != 80 {
		return fmt.Errorf("logout request length = %d", len(packet))
	}
	s.stats.Logouts++
	s.awaitingAuth = false
	s.online = false
	if s.scenario.DropLogoutResponse {
		return nil
	}
	_, err := s.conn.WriteToUDP([]byte{0x04}, client)
	return err
}
