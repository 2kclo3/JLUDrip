package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/retry"
	"github.com/2kclo3/JLUDrip/internal/transport"
)

type Logger interface {
	Info(message string, args ...any)
	Error(message string, args ...any)
}

type Credentials struct {
	Username string
	Password string
}

type Config struct {
	Profile                   drcomd.Profile
	Credentials               Credentials
	MAC                       drcomd.MAC
	Hostname                  string
	OSInfo                    string
	HeartbeatInterval         time.Duration
	HeartbeatFailureThreshold int
	ExchangeTimeout           time.Duration
	LogoutTimeout             time.Duration
	SendKeep40Extra           bool
	LogHeartbeats             bool
	HeartbeatLogEvery         int
	MaxHeartbeatRounds        int
	Backoff                   *retry.Backoff
	Random                    io.Reader
	Logger                    Logger
}

type sessionMaterial struct {
	valid             bool
	salt              drcomd.Salt
	clientIP          drcomd.IPv4
	md5a              drcomd.Digest
	tail1             drcomd.Tail1
	tail2             drcomd.Tail2
	keepAliveVersion  drcomd.Version
	sequence          byte
	heartbeatAttempts int
	heartbeatRounds   int
	heartbeatFailures int
	keep40ExtraCount  int
}

func (m *sessionMaterial) clear() {
	*m = sessionMaterial{}
}

type Client struct {
	transport transport.Transport
	config    Config
	states    *stateTracker
	done      chan struct{}

	runMu      sync.Mutex
	running    bool
	generation int
	material   sessionMaterial
}

func New(clientTransport transport.Transport, cfg Config) (*Client, error) {
	if clientTransport == nil {
		return nil, fmt.Errorf("transport is required")
	}
	if cfg.Backoff == nil {
		return nil, &ConfigError{Field: "backoff is required"}
	}
	if cfg.Random == nil {
		cfg.Random = rand.Reader
	}
	if cfg.Logger == nil {
		cfg.Logger = discardLogger{}
	}
	if cfg.HeartbeatInterval <= 0 {
		return nil, &ConfigError{Field: "heartbeat interval must be positive"}
	}
	if cfg.HeartbeatFailureThreshold < 1 {
		return nil, &ConfigError{Field: "heartbeat failure threshold must be positive"}
	}
	if cfg.ExchangeTimeout <= 0 || cfg.LogoutTimeout <= 0 {
		return nil, &ConfigError{Field: "exchange and logout timeouts must be positive"}
	}
	if cfg.MaxHeartbeatRounds < 0 {
		return nil, &ConfigError{Field: "maximum heartbeat rounds must not be negative"}
	}
	if cfg.HeartbeatLogEvery < 0 {
		return nil, &ConfigError{Field: "heartbeat log interval must not be negative"}
	}
	if cfg.HeartbeatLogEvery == 0 {
		cfg.HeartbeatLogEvery = 100
	}
	if clientTransport.RemoteAddr() == nil {
		return nil, &ConfigError{Field: "transport remote endpoint is required"}
	}
	if !validASCII(cfg.Credentials.Username, 36) {
		return nil, &ConfigError{Field: "username must contain 1..36 ASCII bytes"}
	}
	if !validASCII(cfg.Credentials.Password, 16) {
		return nil, &ConfigError{Field: "password must contain 1..16 ASCII bytes"}
	}
	if !validOptionalASCII(cfg.Hostname, 32) {
		return nil, &ConfigError{Field: "hostname must contain at most 32 ASCII bytes"}
	}
	if !validOptionalASCII(cfg.OSInfo, 55) {
		return nil, &ConfigError{Field: "os_info must contain at most 55 ASCII bytes"}
	}
	return &Client{
		transport: clientTransport,
		config:    cfg,
		states:    newStateTracker(),
		done:      make(chan struct{}),
	}, nil
}

func validASCII(value string, maximum int) bool {
	return value != "" && validOptionalASCII(value, maximum)
}

func validOptionalASCII(value string, maximum int) bool {
	if len(value) > maximum {
		return false
	}
	for i := range value {
		if value[i] > 0x7f {
			return false
		}
	}
	return true
}

func (c *Client) Run(ctx context.Context) error {
	c.runMu.Lock()
	if c.running {
		c.runMu.Unlock()
		return fmt.Errorf("session client is already running")
	}
	c.running = true
	c.runMu.Unlock()

	defer close(c.done)
	defer c.transport.Close()
	c.transition(StateStarting)
	c.transition(StateWaitingForNetwork)

	var runErr error
	for ctx.Err() == nil {
		c.material.clear()
		if err := c.authenticate(ctx); err != nil {
			class := retry.Classify(err)
			if class == retry.ClassAuthReject || class == retry.ClassCredential || class == retry.ClassPolicy || class == retry.ClassInternal {
				if class == retry.ClassAuthReject || class == retry.ClassCredential || class == retry.ClassPolicy {
					c.config.Logger.Info("login rejected", "error_class", class, "next_action", "wait_for_valid_credentials")
					c.transition(StateWaitingForValidCredentials)
				}
				runErr = &Error{Class: class, Err: err}
				break
			}
			if class == retry.ClassCanceled {
				break
			}
			if err := c.reconnect(ctx, class); err != nil {
				break
			}
			continue
		}

		c.config.Backoff.Reset()
		c.runMu.Lock()
		c.generation++
		c.runMu.Unlock()
		c.transition(StateOnline)
		err := c.heartbeatLoop(ctx)
		if err == nil || errors.Is(err, context.Canceled) {
			break
		}
		if err := c.reconnect(ctx, retry.Classify(err)); err != nil {
			break
		}
	}

	c.transition(StateStopping)
	if c.material.valid {
		c.bestEffortLogout()
	}
	c.material.clear()
	c.transition(StateStopped)
	if runErr != nil {
		return runErr
	}
	return nil
}

func (c *Client) State() State {
	return c.states.get()
}

func (c *Client) States() <-chan State {
	return c.states.changes
}

func (c *Client) Done() <-chan struct{} {
	return c.done
}

func (c *Client) Generation() int {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	return c.generation
}

func (c *Client) transition(state State) {
	c.states.set(state)
	c.config.Logger.Info("session state changed", "state", state)
}

func (c *Client) authenticate(ctx context.Context) error {
	c.transition(StateChallenging)
	challenge, err := c.challenge(ctx, 0x02)
	if err != nil {
		return err
	}
	c.transition(StateLoggingIn)
	randomBytes, err := c.randomPair()
	if err != nil {
		return err
	}
	packet, md5a, err := drcomd.BuildLoginRequest(c.config.Profile, drcomd.LoginRequest{
		Username: c.config.Credentials.Username,
		Password: c.config.Credentials.Password,
		Salt:     challenge.Salt,
		MAC:      c.config.MAC,
		ClientIP: challenge.ClientIP,
		Hostname: c.config.Hostname,
		OSInfo:   c.config.OSInfo,
		Random:   randomBytes,
	})
	if err != nil {
		return err
	}
	responsePacket, err := c.exchangeExpected(ctx, packet, func(response []byte) bool {
		return len(response) > 0 && (response[0] == 0x04 || response[0] == 0x05)
	})
	if err != nil {
		return err
	}
	response, err := drcomd.ParseLoginResponse(responsePacket)
	if err != nil {
		return err
	}
	c.material = sessionMaterial{
		valid:            true,
		salt:             challenge.Salt,
		clientIP:         challenge.ClientIP,
		md5a:             md5a,
		tail1:            response.Tail,
		keepAliveVersion: c.config.Profile.InitialKeepAliveVer,
	}
	return nil
}

func (c *Client) challenge(ctx context.Context, sequence byte) (drcomd.ChallengeResponse, error) {
	randomBytes, err := c.randomPair()
	if err != nil {
		return drcomd.ChallengeResponse{}, err
	}
	packet := drcomd.BuildChallengeRequest(c.config.Profile, sequence, randomBytes)
	responsePacket, err := c.exchangeExpected(ctx, packet, func(response []byte) bool {
		return len(response) > 0 && response[0] == 0x02
	})
	if err != nil {
		return drcomd.ChallengeResponse{}, err
	}
	return drcomd.ParseChallengeResponse(responsePacket)
}

func (c *Client) exchangeExpected(ctx context.Context, packet []byte, expected func([]byte) bool) ([]byte, error) {
	exchangeCtx, cancel := context.WithTimeout(ctx, c.config.ExchangeTimeout)
	defer cancel()
	if err := c.transport.Send(exchangeCtx, packet); err != nil {
		return nil, err
	}
	for {
		response, source, err := c.transport.Receive(exchangeCtx)
		if err != nil {
			return nil, err
		}
		if sameEndpoint(source, c.transport.RemoteAddr()) {
			if expected(response) || !isKnownResponse(response) {
				return response, nil
			}
		}
		c.config.Logger.Info("ignored unrelated datagram")
	}
}

func isKnownResponse(packet []byte) bool {
	if len(packet) == 0 {
		return false
	}
	switch packet[0] {
	case 0x02, 0x04, 0x05:
		return true
	case 0x07:
		if len(packet) < 3 || packet[2] != 0x28 {
			return true
		}
		return len(packet) >= 6 && (packet[5] == 0x02 || packet[5] == 0x04 || packet[5] == 0x06)
	default:
		return false
	}
}

func (c *Client) reconnect(ctx context.Context, class retry.Class) error {
	c.material.clear()
	c.transition(StateReconnecting)
	delay := c.config.Backoff.Next()
	c.config.Logger.Info("session retry scheduled", "class", class, "delay", delay)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) randomPair() ([2]byte, error) {
	var pair [2]byte
	if _, err := io.ReadFull(c.config.Random, pair[:]); err != nil {
		return [2]byte{}, fmt.Errorf("generate protocol random bytes: %w", err)
	}
	return pair, nil
}

func (c *Client) bestEffortLogout() {
	c.transition(StateBestEffortLogout)
	ctx, cancel := context.WithTimeout(context.Background(), c.config.LogoutTimeout)
	defer cancel()
	challenge, err := c.challenge(ctx, 0x03)
	if err != nil {
		c.config.Logger.Info("best-effort logout challenge did not complete", "class", retry.Classify(err))
		return
	}
	packet, err := drcomd.BuildLogoutRequest(c.config.Profile, drcomd.LogoutRequest{
		Username: c.config.Credentials.Username,
		Password: c.config.Credentials.Password,
		Salt:     challenge.Salt,
		MAC:      c.config.MAC,
		Tail:     c.material.tail1,
	})
	if err != nil {
		return
	}
	response, err := c.exchangeExpected(ctx, packet, func(response []byte) bool {
		return len(response) > 0 && response[0] == 0x04
	})
	if err != nil {
		c.config.Logger.Info("best-effort logout did not complete", "class", retry.Classify(err))
		return
	}
	if err := drcomd.ParseLogoutResponse(response); err != nil {
		c.config.Logger.Info("best-effort logout response was not accepted", "class", retry.Classify(err))
	}
}

func sameEndpoint(left, right net.Addr) bool {
	leftUDP, leftOK := left.(*net.UDPAddr)
	rightUDP, rightOK := right.(*net.UDPAddr)
	if leftOK && rightOK {
		return leftUDP.Port == rightUDP.Port && leftUDP.IP.Equal(rightUDP.IP)
	}
	return left != nil && right != nil && left.Network() == right.Network() && left.String() == right.String()
}

type discardLogger struct{}

func (discardLogger) Info(string, ...any)  {}
func (discardLogger) Error(string, ...any) {}
