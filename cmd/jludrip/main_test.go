package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestProbeRefusesRealNetworkWithoutConfirmationBeforeNetworkInspection(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"probe", "--config", "../../testdata/configs/valid.toml"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--confirm-real-network") {
		t.Fatalf("run() error = %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected output: %s", stdout.String())
	}
}
