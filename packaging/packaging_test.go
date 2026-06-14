package packaging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackagingContainsNoCredentials(t *testing.T) {
	files := []string{
		"systemd/jludrip.service",
		"NetworkManager/90-jludrip",
		"system-sleep/jludrip",
		"../scripts/install-popos.sh",
		"../scripts/uninstall-popos.sh",
	}
	for _, name := range files {
		data, err := os.ReadFile(filepath.Clean(name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		lower := strings.ToLower(string(data))
		for _, forbidden := range []string{"your_password", "synthetic-secret", "username =", "password ="} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("%s contains credential material %q", name, forbidden)
			}
		}
	}
}

func TestSystemdUnitUsesHardenedForegroundRun(t *testing.T) {
	data, err := os.ReadFile("systemd/jludrip.service")
	if err != nil {
		t.Fatal(err)
	}
	unit := string(data)
	for _, required := range []string{
		"User=jludrip", "ExecStart=/usr/local/bin/jludrip run --config /etc/jludrip/config.toml",
		"Restart=always", "NoNewPrivileges=yes", "ProtectHome=yes", "RestrictAddressFamilies=AF_INET", "LimitCORE=0",
	} {
		if !strings.Contains(unit, required) {
			t.Fatalf("unit missing %q", required)
		}
	}
}

func TestInstallerDoesNotOverwriteOrStartByDefault(t *testing.T) {
	data, err := os.ReadFile("../scripts/install-popos.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	if strings.Contains(script, "install -o jludrip -g jludrip -m 0600") || strings.Contains(script, "probe --") {
		t.Fatal("installer writes a configuration or runs probe")
	}
	if !strings.Contains(script, `if [ -e /etc/jludrip/config.toml ]`) || !strings.Contains(script, `if [ "$start_service" = true ]`) {
		t.Fatal("installer lacks config preservation or explicit start guard")
	}
}

func TestHooksDoNotReadConfigurationOrEnvironment(t *testing.T) {
	for _, name := range []string{"NetworkManager/90-jludrip", "system-sleep/jludrip"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if strings.Contains(text, "config.toml") || strings.Contains(text, "env") || strings.Contains(text, "printenv") {
			t.Fatalf("%s reads configuration or environment", name)
		}
	}
}
