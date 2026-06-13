package sessiontest

import (
	"context"
	"testing"
	"time"

	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/transport"
)

func TestFakeServerChallenge(t *testing.T) {
	server, err := NewFakeServer(NormalScenario())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := transport.NewUDP(nil, server.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	packet := drcomd.BuildChallengeRequest(drcomd.DefaultUnverifiedProfile(), 2, [2]byte{1, 2})
	if err := client.Send(context.Background(), packet); err != nil {
		t.Fatal(err)
	}
	response, _, err := client.Receive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drcomd.ParseChallengeResponse(response); err != nil {
		t.Fatal(err)
	}
	if server.Stats().Challenges != 1 {
		t.Fatal("challenge was not counted")
	}
}
