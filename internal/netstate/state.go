package netstate

import (
	"context"
	"fmt"

	"github.com/2kclo3/JLUDrip/internal/netinfo"
)

type SSIDChecker interface {
	CurrentSSID(ctx context.Context, iface string) (ssid string, ok bool, err error)
}

type WiFiState struct {
	Interface         string
	Up                bool
	HasIPv4           bool
	SSIDKnown         bool
	SSIDMatchesTarget bool
	TargetSSID        string
}

func Evaluate(ctx context.Context, checker SSIDChecker, info netinfo.Info, targetSSID string) (WiFiState, error) {
	state := WiFiState{
		Interface:  info.Name,
		Up:         info.Up(),
		HasIPv4:    len(info.IPv4) > 0,
		TargetSSID: targetSSID,
	}
	if !state.Up || !state.HasIPv4 {
		return state, nil
	}
	if checker == nil {
		return state, nil
	}
	ssid, ok, err := checker.CurrentSSID(ctx, info.Name)
	if err != nil {
		return state, fmt.Errorf("ssid_check_failed: %w", err)
	}
	state.SSIDKnown = ok
	state.SSIDMatchesTarget = ok && ssid == targetSSID
	return state, nil
}
