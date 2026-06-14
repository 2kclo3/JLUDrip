package netstate

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/2kclo3/JLUDrip/internal/netinfo"
)

type stubSSIDChecker struct {
	ssid string
	ok   bool
	err  error
}

func (s stubSSIDChecker) CurrentSSID(context.Context, string) (string, bool, error) {
	return s.ssid, s.ok, s.err
}

func TestEvaluateSSIDMatch(t *testing.T) {
	state, err := Evaluate(context.Background(), stubSSIDChecker{ssid: "JLU.PC", ok: true}, netinfo.Info{
		Name:  "wlan0",
		Flags: net.FlagUp,
		IPv4:  []net.IP{net.IPv4(10, 67, 18, 6)},
	}, "JLU.PC")
	if err != nil {
		t.Fatal(err)
	}
	if !state.Up || !state.HasIPv4 || !state.SSIDKnown || !state.SSIDMatchesTarget {
		t.Fatalf("state = %+v", state)
	}
}

func TestEvaluateSSIDMismatchAndUnknown(t *testing.T) {
	for _, checker := range []stubSSIDChecker{
		{ssid: "PrivateLab", ok: true},
		{ok: false},
	} {
		state, err := Evaluate(context.Background(), checker, netinfo.Info{
			Name:  "wlan0",
			Flags: net.FlagUp,
			IPv4:  []net.IP{net.IPv4(10, 67, 18, 6)},
		}, "JLU.PC")
		if err != nil {
			t.Fatal(err)
		}
		if state.SSIDMatchesTarget {
			t.Fatalf("mismatch/unknown accepted: %+v", state)
		}
	}
}

func TestEvaluateSSIDError(t *testing.T) {
	_, err := Evaluate(context.Background(), stubSSIDChecker{err: errors.New("dbus unavailable")}, netinfo.Info{
		Name:  "wlan0",
		Flags: net.FlagUp,
		IPv4:  []net.IP{net.IPv4(10, 67, 18, 6)},
	}, "JLU.PC")
	if err == nil {
		t.Fatal("SSID checker error ignored")
	}
}
