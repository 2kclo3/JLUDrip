package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadValid(t *testing.T) {
	cfg, err := Load("../../testdata/configs/valid.toml")
	if err != nil {
		t.Fatalf("Load(valid): %v", err)
	}
	if cfg.Port != 61440 || cfg.Profile.Name == "" {
		t.Fatalf("unexpected config: %s", cfg.String())
	}
}

func TestDecodeErrorsDoNotExposeSource(t *testing.T) {
	secret := "synthetic-secret-that-must-not-appear"
	path := filepath.Join(t.TempDir(), "broken.toml")
	data := "password = \"" + secret + "\"\nunknown_field = true\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil {
		t.Fatal("unknown field accepted")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("decode error exposed source content")
	}
}

func TestLoadInvalid(t *testing.T) {
	if _, err := Load("../../testdata/configs/invalid.toml"); err == nil {
		t.Fatal("Load(invalid) succeeded")
	}
}

func TestConfigStringRedactsSensitiveValues(t *testing.T) {
	cfg, err := Load("../../testdata/configs/valid.toml")
	if err != nil {
		t.Fatal(err)
	}
	output := cfg.String()
	for _, forbidden := range []string{cfg.Username, cfg.Password, cfg.MAC, cfg.BindIP} {
		if forbidden != "auto" && strings.Contains(output, forbidden) {
			t.Fatalf("config String contains sensitive value %q", forbidden)
		}
	}
	if !strings.Contains(output, "unverified") {
		t.Fatal("config String does not mark profile unverified")
	}
}

func TestDefaults(t *testing.T) {
	cfg := Default()
	if cfg.Port != 61440 || cfg.HeartbeatInterval.String() != "20s" || cfg.Profile.LocalPort != 61440 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestProfileHexValidation(t *testing.T) {
	cfg := Default()
	cfg.Server = "auth.example.invalid"
	cfg.Username = "synthetic_user"
	cfg.Password = "synthetic-secret"
	cfg.Interface = "test0"
	cfg.Profile.AuthVersion = "0x123"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "unverified") {
		t.Fatalf("unexpected validation result: %v", err)
	}
}

func TestProfileLocalPortValidation(t *testing.T) {
	cfg := Default()
	cfg.Server = "auth.example.invalid"
	cfg.Username = "synthetic_user"
	cfg.Password = "synthetic-secret"
	cfg.Interface = "test0"
	cfg.Profile.BindLocalPort = true
	cfg.Profile.LocalPort = 0
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "local_port") {
		t.Fatalf("unexpected validation result: %v", err)
	}
	cfg.Profile.BindLocalPort = false
	if err := cfg.Validate(); err != nil {
		t.Fatalf("random local port mode rejected: %v", err)
	}
}
