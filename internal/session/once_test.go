package session

import (
	"context"
	"testing"

	"github.com/2kclo3/JLUDrip/internal/session/sessiontest"
)

func TestSessionMaximumHeartbeatRoundsLogsOut(t *testing.T) {
	client, server := newTestClient(t, sessiontest.NormalScenario(), nil)
	defer server.Close()
	client.config.MaxHeartbeatRounds = 1
	if err := client.Run(context.Background()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	stats := server.Stats()
	if stats.SuccessfulRounds != 1 || stats.Logouts != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}
