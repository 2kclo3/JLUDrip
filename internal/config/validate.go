package config

import (
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"strings"
	"time"
)

func (c Config) Validate() error {
	if strings.TrimSpace(c.Server) == "" {
		return fmt.Errorf("config server must not be empty")
	}
	if strings.ContainsAny(c.Server, "/\\ 	\r\n") {
		return fmt.Errorf("config server must be a hostname or IPv4 address")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("config port must be in range 1..65535")
	}
	if c.Username == "" {
		return fmt.Errorf("config username must not be empty")
	}
	if c.Password == "" {
		return fmt.Errorf("config password must not be empty")
	}
	if strings.TrimSpace(c.Interface) == "" {
		return fmt.Errorf("config interface must be explicitly set")
	}
	if err := validateTargetSSID(c.TargetSSID); err != nil {
		return err
	}
	if !strings.EqualFold(c.BindIP, "auto") {
		ip := net.ParseIP(strings.TrimSpace(c.BindIP))
		if ip == nil || ip.To4() == nil {
			return fmt.Errorf("config bind_ip must be auto or a valid IPv4 address")
		}
	}
	if !strings.EqualFold(c.MAC, "auto") {
		mac, err := net.ParseMAC(strings.TrimSpace(c.MAC))
		if err != nil || len(mac) != 6 {
			return fmt.Errorf("config mac must be auto or a valid 6-byte MAC address")
		}
	}
	if c.HeartbeatInterval.Duration() < 10*time.Second {
		return fmt.Errorf("config heartbeat_interval must be at least 10s")
	}
	if c.HeartbeatInterval.Duration() > 24*time.Hour {
		return fmt.Errorf("config heartbeat_interval must not exceed 24h")
	}
	if err := c.Reconnect.validate(); err != nil {
		return err
	}
	if err := c.Profile.validate(); err != nil {
		return fmt.Errorf("profile configuration: %w", err)
	}
	return nil
}

func validateTargetSSID(value string) error {
	if value == "" {
		return fmt.Errorf("config target_ssid must not be empty")
	}
	if len([]byte(value)) > 32 {
		return fmt.Errorf("config target_ssid must be 1..32 bytes")
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] == 0x7f {
			return fmt.Errorf("config target_ssid must not contain control characters")
		}
	}
	return nil
}

func (r ReconnectConfig) validate() error {
	if r.InitialDelay.Duration() < 100*time.Millisecond {
		return fmt.Errorf("config reconnect.initial_delay must be at least 100ms")
	}
	if r.MaxDelay.Duration() < r.InitialDelay.Duration() {
		return fmt.Errorf("config reconnect.max_delay must not be less than initial_delay")
	}
	if r.MaxDelay.Duration() > 24*time.Hour {
		return fmt.Errorf("config reconnect.max_delay must not exceed 24h")
	}
	if math.IsNaN(r.Multiplier) || math.IsInf(r.Multiplier, 0) || r.Multiplier < 1 || r.Multiplier > 10 {
		return fmt.Errorf("config reconnect.multiplier must be in range 1..10")
	}
	if math.IsNaN(r.Jitter) || math.IsInf(r.Jitter, 0) || r.Jitter < 0 || r.Jitter > 1 {
		return fmt.Errorf("config reconnect.jitter must be in range 0..1")
	}
	return nil
}

func (p ProfileConfig) validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("profile name must not be empty")
	}
	if _, err := p.ChallengeVersionByte(); err != nil {
		return fmt.Errorf("challenge_version: %w", err)
	}
	if _, err := p.AuthVersionBytes(); err != nil {
		return fmt.Errorf("auth_version: %w", err)
	}
	if _, err := p.AdapterNumByte(); err != nil {
		return fmt.Errorf("adapter_num: %w", err)
	}
	if p.BindLocalPort && (p.LocalPort < 1 || p.LocalPort > 65535) {
		return fmt.Errorf("local_port must be in range 1..65535 when bind_local_port is true")
	}
	if !p.BindLocalPort && (p.LocalPort < 0 || p.LocalPort > 65535) {
		return fmt.Errorf("local_port must be zero or in range 1..65535")
	}
	if _, err := parseHexBytes(p.InitialKeepAliveVersion, 2); err != nil {
		return fmt.Errorf("initial_keepalive_version: %w", err)
	}
	if _, err := parseHexByte(p.ControlCheck); err != nil {
		return fmt.Errorf("control_check: %w", err)
	}
	if _, err := parseHexByte(p.IPDog); err != nil {
		return fmt.Errorf("ip_dog: %w", err)
	}
	return nil
}

func (p ProfileConfig) ChallengeVersionByte() (byte, error) {
	return parseHexByte(p.ChallengeVersion)
}

func (p ProfileConfig) AdapterNumByte() (byte, error) {
	return parseHexByte(p.AdapterNum)
}

func (p ProfileConfig) AuthVersionBytes() ([2]byte, error) {
	data, err := parseHexBytes(p.AuthVersion, 2)
	if err != nil {
		return [2]byte{}, err
	}
	return [2]byte(data), nil
}

func (p ProfileConfig) InitialKeepAliveVersionBytes() ([2]byte, error) {
	data, err := parseHexBytes(p.InitialKeepAliveVersion, 2)
	if err != nil {
		return [2]byte{}, err
	}
	return [2]byte(data), nil
}

func (p ProfileConfig) ControlCheckByte() (byte, error) {
	return parseHexByte(p.ControlCheck)
}

func (p ProfileConfig) IPDogByte() (byte, error) {
	return parseHexByte(p.IPDog)
}

func parseHexByte(value string) (byte, error) {
	data, err := parseHexBytes(value, 1)
	if err != nil {
		return 0, err
	}
	return data[0], nil
}

func parseHexBytes(value string, size int) ([]byte, error) {
	value = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), "0x")
	if len(value) != size*2 {
		return nil, fmt.Errorf("must contain exactly %d hexadecimal bytes", size)
	}
	data, err := hex.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("must be hexadecimal")
	}
	return data, nil
}
