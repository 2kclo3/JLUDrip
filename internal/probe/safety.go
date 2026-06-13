package probe

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/2kclo3/JLUDrip/internal/config"
)

const (
	MaxRequestsHardLimit   = 20
	MaxTotalTimeout        = 2 * time.Minute
	MaxIOTimeout           = 30 * time.Second
	MaxHeartbeatRounds     = 3
	DefaultMaxRequests     = 3
	DefaultTotalTimeout    = 30 * time.Second
	DefaultIOTimeout       = 3 * time.Second
	DefaultHeartbeatRounds = 1
)

type Stage string

const (
	StageChallenge Stage = "challenge"
	StageLogin     Stage = "login"
	StageHeartbeat Stage = "heartbeat"
	StageLogout    Stage = "logout"
	StageFull      Stage = "full"
)

type Options struct {
	Stage              Stage
	ConfirmRealNetwork bool
	MaxRequests        int
	TotalTimeout       time.Duration
	IOTimeout          time.Duration
	NoLogout           bool
	HeartbeatRounds    int
}

func DefaultOptions() Options {
	return Options{
		Stage:           StageChallenge,
		MaxRequests:     DefaultMaxRequests,
		TotalTimeout:    DefaultTotalTimeout,
		IOTimeout:       DefaultIOTimeout,
		HeartbeatRounds: DefaultHeartbeatRounds,
	}
}

type SafetyError struct {
	Reason string
}

func (e *SafetyError) Error() string {
	return "probe safety check failed: " + e.Reason
}

func ParseStage(value string) (Stage, error) {
	stage := Stage(strings.ToLower(strings.TrimSpace(value)))
	switch stage {
	case StageChallenge, StageLogin, StageHeartbeat, StageLogout, StageFull:
		return stage, nil
	default:
		return "", &SafetyError{Reason: "stage must be challenge, login, heartbeat, logout, or full"}
	}
}

func RequiresConfirmation(server string) bool {
	server = strings.TrimSpace(server)
	if strings.EqualFold(server, "localhost") {
		return false
	}
	ip := net.ParseIP(server)
	return ip == nil || !ip.IsLoopback()
}

func ValidateSafety(cfg config.Config, options Options, resolvedIP net.IP) error {
	if err := ValidateOptions(cfg, options); err != nil {
		return err
	}
	if resolvedIP == nil || resolvedIP.To4() == nil {
		return &SafetyError{Reason: "configured server did not resolve to IPv4"}
	}
	if !resolvedIP.IsLoopback() && !options.ConfirmRealNetwork {
		return &SafetyError{Reason: "--confirm-real-network is required because probe sends a small number of UDP authentication packets to the configured server"}
	}
	return nil
}

func ValidateOptions(cfg config.Config, options Options) error {
	if strings.TrimSpace(cfg.Server) == "" || cfg.Port < 1 || cfg.Port > 65535 {
		return &SafetyError{Reason: "configured server and port are invalid"}
	}
	if options.MaxRequests < 1 || options.MaxRequests > MaxRequestsHardLimit {
		return &SafetyError{Reason: fmt.Sprintf("max_requests must be in range 1..%d", MaxRequestsHardLimit)}
	}
	if options.TotalTimeout <= 0 || options.TotalTimeout > MaxTotalTimeout {
		return &SafetyError{Reason: "total_timeout must be positive and no more than 2m"}
	}
	if options.IOTimeout <= 0 || options.IOTimeout > MaxIOTimeout || options.IOTimeout > options.TotalTimeout {
		return &SafetyError{Reason: "io_timeout must be positive, no more than 30s, and no greater than total_timeout"}
	}
	if options.HeartbeatRounds < 1 || options.HeartbeatRounds > MaxHeartbeatRounds {
		return &SafetyError{Reason: fmt.Sprintf("heartbeat_rounds must be in range 1..%d", MaxHeartbeatRounds)}
	}
	if options.Stage != StageChallenge && (cfg.Username == "" || cfg.Password == "") {
		return &SafetyError{Reason: "the selected stage requires configured credentials"}
	}
	if options.Stage == StageLogout && options.NoLogout {
		return &SafetyError{Reason: "logout stage cannot be combined with no_logout"}
	}
	minimum := minimumRequests(options)
	if options.MaxRequests < minimum {
		return &SafetyError{Reason: fmt.Sprintf("max_requests is too small for the selected stage; at least %d are required", minimum)}
	}
	return nil
}

func minimumRequests(options Options) int {
	switch options.Stage {
	case StageChallenge:
		return 1
	case StageLogin:
		if options.NoLogout {
			return 2
		}
		return 4
	case StageLogout:
		return 4
	case StageHeartbeat, StageFull:
		requests := 2 + 1 + options.HeartbeatRounds*3 // challenge/login, first extra, heartbeat triples
		if !options.NoLogout {
			requests += 2
		}
		return requests
	default:
		return MaxRequestsHardLimit + 1
	}
}
