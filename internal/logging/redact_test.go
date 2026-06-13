package logging

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestRedaction(t *testing.T) {
	username := "synthetic_user"
	mac := "02:00:00:00:00:01"
	ip := "192.0.2.10"
	secret := "synthetic-secret"

	values := []struct {
		name     string
		original string
		redacted string
	}{
		{"username", username, RedactUsername(username)},
		{"mac", mac, RedactMAC(mac)},
		{"ip", ip, RedactIP(ip)},
		{"secret", secret, RedactSecret(secret)},
	}
	for _, value := range values {
		if strings.Contains(value.redacted, value.original) {
			t.Fatalf("%s was not redacted", value.name)
		}
	}

	var out bytes.Buffer
	logger := New(&out, slog.LevelInfo)
	logger.Info("configuration",
		"username", RedactUsername(username),
		"password", RedactSecret(secret),
		"mac", RedactMAC(mac),
		"ip", RedactIP(ip),
	)
	logged := out.String()
	for _, forbidden := range []string{username, mac, ip, secret} {
		if strings.Contains(logged, forbidden) {
			t.Fatalf("log contains sensitive value %q", forbidden)
		}
	}
}
