package netinfo

import (
	"fmt"
	"net"
	"strings"
)

type Info struct {
	Name  string
	Flags net.Flags
	IPv4  []net.IP
	MAC   net.HardwareAddr
}

func (i Info) Up() bool {
	return i.Flags&net.FlagUp != 0
}

func Inspect(name string) (Info, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Info{}, fmt.Errorf("interface must be explicitly configured")
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return Info{}, fmt.Errorf("look up interface %q: %w", name, err)
	}
	addresses, err := IPv4Addresses(iface)
	if err != nil {
		return Info{}, err
	}
	var mac net.HardwareAddr
	if len(iface.HardwareAddr) == 6 {
		mac = append(net.HardwareAddr(nil), iface.HardwareAddr...)
	}
	return Info{Name: iface.Name, Flags: iface.Flags, IPv4: addresses, MAC: mac}, nil
}

func ResolveBindIPv4(info Info, configured string) (net.IP, error) {
	if strings.EqualFold(strings.TrimSpace(configured), "auto") {
		if len(info.IPv4) == 0 {
			return nil, fmt.Errorf("interface has no IPv4 address")
		}
		if len(info.IPv4) != 1 {
			return nil, fmt.Errorf("interface has multiple IPv4 addresses; configure bind_ip explicitly")
		}
		return append(net.IP(nil), info.IPv4[0]...), nil
	}
	ip, err := ParseIPv4(configured)
	if err != nil {
		return nil, err
	}
	if !ContainsIPv4(info.IPv4, ip) {
		return nil, fmt.Errorf("configured bind_ip does not belong to the interface")
	}
	return ip, nil
}

func ResolveMAC(info Info, configured string) (net.HardwareAddr, error) {
	if strings.EqualFold(strings.TrimSpace(configured), "auto") {
		if len(info.MAC) != 6 {
			return nil, fmt.Errorf("interface has no usable MAC address")
		}
		return append(net.HardwareAddr(nil), info.MAC...), nil
	}
	return ParseMAC(configured)
}
