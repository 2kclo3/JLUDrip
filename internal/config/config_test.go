package config

import (
	"fmt"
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
	if cfg.TargetSSID != DefaultTargetSSID {
		t.Fatalf("target_ssid = %q", cfg.TargetSSID)
	}
}

func TestLoadExampleConfig(t *testing.T) {
	if _, err := Load("../../configs/config.example.toml"); err != nil {
		t.Fatalf("Load(config.example.toml): %v", err)
	}
}

func TestLoadTOMLStringForms(t *testing.T) {
	for _, quote := range []string{"\"", "'"} {
		t.Run(fmt.Sprintf("quote_%q", quote), func(t *testing.T) {
			path := writeConfig(t, minimalConfig(quote))
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("Load(): %v", err)
			}
			if cfg.Username != "synthetic_user" || cfg.Password != "synthetic-secret" {
				t.Fatal("quoted credentials were not decoded")
			}
		})
	}
}

func TestUnknownFieldReportsPathAndPositionWithoutSecrets(t *testing.T) {
	secret := "synthetic-secret-that-must-not-appear"
	document := minimalConfig("\"") + "\n[profile]\nunsupported_option = true\n"
	document = strings.Replace(document, "synthetic-secret", secret, 1)
	path := writeConfig(t, document)
	_, err := Load(path)
	if err == nil {
		t.Fatal("unknown field accepted")
	}
	message := err.Error()
	if !strings.Contains(message, "unknown field profile.unsupported_option") || !strings.Contains(message, path+":") {
		t.Fatalf("error lacks field or position: %v", err)
	}
	if strings.Contains(message, secret) {
		t.Fatal("unknown-field error exposed password")
	}
}

func TestSyntaxErrorReportsPositionWithoutSecrets(t *testing.T) {
	secret := "synthetic-secret-that-must-not-appear"
	document := "server = \"auth.example.invalid\"\nusername = \"synthetic_user\"\npassword = \"" + secret + "\n"
	path := writeConfig(t, document)
	_, err := Load(path)
	if err == nil {
		t.Fatal("invalid TOML accepted")
	}
	message := err.Error()
	if !strings.Contains(message, "decode TOML config "+path+":3:") {
		t.Fatalf("error lacks file and position: %v", err)
	}
	if strings.Contains(message, secret) {
		t.Fatal("syntax error exposed password")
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
	if !strings.Contains(err.Error(), "unknown field unknown_field") {
		t.Fatalf("unknown field name missing from error: %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("decode error exposed source content")
	}
}

func writeConfig(t *testing.T, document string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func minimalConfig(quote string) string {
	return fmt.Sprintf(`server = %sauth.example.invalid%s
username = %ssynthetic_user%s
password = %ssynthetic-secret%s
interface = %stest0%s
`, quote, quote, quote, quote, quote, quote, quote, quote)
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
}

func TestDefaults(t *testing.T) {
	cfg := Default()
	if cfg.Port != 61440 || cfg.TargetSSID != "JLU.PC" || cfg.HeartbeatInterval.String() != "20s" || cfg.Profile.LocalPort != 61440 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestTargetSSIDValidation(t *testing.T) {
	cfg := Default()
	cfg.Server = "auth.example.invalid"
	cfg.Username = "synthetic_user"
	cfg.Password = "synthetic-secret"
	cfg.Interface = "test0"
	for _, value := range []string{"", "line\nbreak", strings.Repeat("a", 33)} {
		cfg.TargetSSID = value
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "target_ssid") {
			t.Fatalf("target_ssid %q validation = %v", value, err)
		}
	}
}

func TestProfileHexValidation(t *testing.T) {
	cfg := Default()
	cfg.Server = "auth.example.invalid"
	cfg.Username = "synthetic_user"
	cfg.Password = "synthetic-secret"
	cfg.Interface = "test0"
	cfg.Profile.AuthVersion = "0x123"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "profile configuration") {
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
