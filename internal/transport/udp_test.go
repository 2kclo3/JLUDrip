package transport

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestUDPLocalRoundTrip(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	client, err := NewUDP(nil, server.LocalAddr().(*net.UDPAddr), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	done := make(chan error, 1)
	go func() {
		buffer := make([]byte, 32)
		n, addr, err := server.ReadFromUDP(buffer)
		if err == nil {
			_, err = server.WriteToUDP([]byte{byte(n)}, addr)
		}
		done <- err
	}()

	if err := client.Send(context.Background(), []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	packet, from, err := client.Receive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(packet) != 1 || from.String() != server.LocalAddr().String() {
		t.Fatalf("unexpected response metadata")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestUDPReceiveCancellation(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := NewUDP(nil, server.LocalAddr().(*net.UDPAddr), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := client.Receive(ctx)
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Receive() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Receive did not unblock after cancellation")
	}
}

func TestUDPReceiveTimeout(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := NewUDP(nil, server.LocalAddr().(*net.UDPAddr), 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_, _, err = client.Receive(context.Background())
	if !IsTimeout(err) {
		t.Fatalf("Receive() error = %v", err)
	}
}
