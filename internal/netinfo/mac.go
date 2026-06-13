package netinfo

import (
	"fmt"
	"net"
	"strings"
)

func ParseMAC(value string) (net.HardwareAddr, error) {
	hw, err := net.ParseMAC(strings.TrimSpace(value))
	if err != nil || len(hw) != 6 {
		return nil, fmt.Errorf("invalid 6-byte MAC address")
	}
	return append(net.HardwareAddr(nil), hw...), nil
}

func HardwareAddress(iface *net.Interface) (net.HardwareAddr, error) {
	if len(iface.HardwareAddr) != 6 {
		return nil, fmt.Errorf("interface has no 6-byte hardware address")
	}
	return append(net.HardwareAddr(nil), iface.HardwareAddr...), nil
}
