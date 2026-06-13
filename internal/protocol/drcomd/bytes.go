package drcomd

import (
	"fmt"
	"net"
	"strings"
)

func putFixedASCII(dst []byte, value, field string) error {
	if !isASCII(value) {
		return fmt.Errorf("%s must contain ASCII bytes only", field)
	}
	if len(value) > len(dst) {
		return fmt.Errorf("%s exceeds %d bytes", field, len(dst))
	}
	copy(dst, value)
	return nil
}

func validateCredential(value, field string, max int) error {
	if value == "" {
		return fmt.Errorf("%s must not be empty", field)
	}
	if !isASCII(value) {
		return fmt.Errorf("%s must contain ASCII bytes only", field)
	}
	if len(value) > max {
		return fmt.Errorf("%s exceeds %d bytes", field, max)
	}
	return nil
}

func isASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] > 0x7f {
			return false
		}
	}
	return true
}

func ParseMAC(value string) (MAC, error) {
	hw, err := net.ParseMAC(strings.TrimSpace(value))
	if err != nil || len(hw) != 6 {
		return MAC{}, fmt.Errorf("invalid 6-byte MAC address")
	}
	return MAC(hw), nil
}

func ParseIPv4(value string) (IPv4, error) {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil || ip.To4() == nil {
		return IPv4{}, fmt.Errorf("invalid IPv4 address")
	}
	return IPv4(ip.To4()), nil
}
