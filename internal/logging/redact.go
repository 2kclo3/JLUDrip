package logging

import (
	"net"
	"strings"
)

const redacted = "<redacted>"

func RedactSecret(string) string {
	return redacted
}

func RedactUsername(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "<unset>"
	}
	runes := []rune(value)
	if len(runes) < 3 {
		return redacted
	}
	return string(runes[0]) + strings.Repeat("*", len(runes)-1)
}

func RedactMAC(value string) string {
	hw, err := net.ParseMAC(strings.TrimSpace(value))
	if err != nil || len(hw) != 6 {
		return redacted
	}
	return strings.ToLower(hw.String()[:5]) + ":**:**:**:**"
}

func RedactIP(value string) string {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil {
		return redacted
	}
	v4 := ip.To4()
	if v4 == nil {
		return redacted
	}
	return net.IPv4(v4[0], v4[1], 0, 0).String() + "/16"
}
