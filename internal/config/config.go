package config

import (
	"fmt"
	"net"
	"time"

	securelog "github.com/2kclo3/JLUDrip/internal/logging"
)

const (
	DefaultPort              = 61440
	DefaultHeartbeatInterval = 20 * time.Second
	DefaultTargetSSID        = "JLU.PC"
)

type Duration time.Duration

func (d *Duration) UnmarshalText(text []byte) error {
	value, err := time.ParseDuration(string(text))
	if err != nil {
		return fmt.Errorf("invalid duration")
	}
	*d = Duration(value)
	return nil
}

func (d Duration) MarshalText() ([]byte, error) {
	return []byte(d.String()), nil
}

func (d Duration) Duration() time.Duration {
	return time.Duration(d)
}

func (d Duration) String() string {
	return time.Duration(d).String()
}

type ReconnectConfig struct {
	InitialDelay Duration `toml:"initial_delay"`
	MaxDelay     Duration `toml:"max_delay"`
	Multiplier   float64  `toml:"multiplier"`
	Jitter       float64  `toml:"jitter"`
}

type ProfileConfig struct {
	Name                    string `toml:"name"`
	ChallengeVersion        string `toml:"challenge_version"`
	AuthVersion             string `toml:"auth_version"`
	AdapterNum              string `toml:"adapter_num"`
	ControlCheck            string `toml:"control_check"`
	IPDog                   string `toml:"ip_dog"`
	InitialKeepAliveVersion string `toml:"initial_keepalive_version"`
	BindLocalPort           bool   `toml:"bind_local_port"`
	LocalPort               int    `toml:"local_port"`
}

type Config struct {
	Server            string          `toml:"server"`
	Port              int             `toml:"port"`
	Username          string          `toml:"username"`
	Password          string          `toml:"password"`
	Interface         string          `toml:"interface"`
	TargetSSID        string          `toml:"target_ssid"`
	BindIP            string          `toml:"bind_ip"`
	MAC               string          `toml:"mac"`
	Hostname          string          `toml:"hostname"`
	OSInfo            string          `toml:"os_info"`
	HeartbeatInterval Duration        `toml:"heartbeat_interval"`
	Reconnect         ReconnectConfig `toml:"reconnect"`
	Profile           ProfileConfig   `toml:"profile"`
}

func Default() Config {
	return Config{
		Port:              DefaultPort,
		TargetSSID:        DefaultTargetSSID,
		BindIP:            "auto",
		MAC:               "auto",
		HeartbeatInterval: Duration(DefaultHeartbeatInterval),
		Reconnect: ReconnectConfig{
			InitialDelay: Duration(time.Second),
			MaxDelay:     Duration(time.Minute),
			Multiplier:   2,
			Jitter:       0.2,
		},
		Profile: ProfileConfig{
			Name:                    "jlu-current-validated",
			ChallengeVersion:        "0x6a",
			AuthVersion:             "0x6a00",
			AdapterNum:              "0x05",
			ControlCheck:            "0x20",
			IPDog:                   "0x01",
			InitialKeepAliveVersion: "0xdc02",
			BindLocalPort:           true,
			LocalPort:               DefaultPort,
		},
	}
}

func (c Config) String() string {
	return fmt.Sprintf(
		"server=%s port=%d username=%s password=%s interface=%s target_ssid=%s bind_ip=%s mac=%s hostname=%s os_info=%s heartbeat_interval=%s profile=%s",
		redactServer(c.Server),
		c.Port,
		securelog.RedactUsername(c.Username),
		securelog.RedactSecret(c.Password),
		c.Interface,
		redactConfiguredSSID(c.TargetSSID),
		redactConfiguredIP(c.BindIP),
		redactConfiguredMAC(c.MAC),
		redactConfiguredText(c.Hostname),
		c.OSInfo,
		c.HeartbeatInterval,
		c.Profile.Name,
	)
}

func redactConfiguredSSID(value string) string {
	if value == DefaultTargetSSID {
		return value
	}
	return redactConfiguredText(value)
}

func redactConfiguredText(value string) string {
	if value == "" {
		return "<unset>"
	}
	return "<configured>"
}

func redactServer(value string) string {
	if net.ParseIP(value) != nil {
		return securelog.RedactIP(value)
	}
	return value
}

func redactConfiguredIP(value string) string {
	if value == "auto" || value == "" {
		return value
	}
	return securelog.RedactIP(value)
}

func redactConfiguredMAC(value string) string {
	if value == "auto" || value == "" {
		return value
	}
	return securelog.RedactMAC(value)
}
