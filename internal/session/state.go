package session

import "sync"

type State string

const (
	StateStarting                   State = "starting"
	StateWaitingForNetwork          State = "waiting_for_network"
	StateWaitingForTargetSSID       State = "waiting_for_target_ssid"
	StateWaitingForValidCredentials State = "waiting_for_valid_credentials"
	StateReloadingConfig            State = "reloading_config"
	StateChallenging                State = "challenging"
	StateLoggingIn                  State = "logging_in"
	StateOnline                     State = "online"
	StateReconnecting               State = "reconnecting"
	StateStopping                   State = "stopping"
	StateBestEffortLogout           State = "best_effort_logout"
	StateStopped                    State = "stopped"
)

type stateTracker struct {
	mu      sync.RWMutex
	current State
	changes chan State
}

func newStateTracker() *stateTracker {
	return &stateTracker{current: StateStarting, changes: make(chan State, 64)}
}

func (s *stateTracker) set(state State) {
	s.mu.Lock()
	s.current = state
	s.mu.Unlock()
	select {
	case s.changes <- state:
	default:
	}
}

func (s *stateTracker) get() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}
