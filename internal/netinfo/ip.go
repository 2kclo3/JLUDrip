package netinfo

import (
	"fmt"
	"net"
	"strings"
)

func ParseIPv4(value string) (net.IP, error) {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil || ip.To4() == nil {
		return nil, fmt.Errorf("invalid IPv4 address")
	}
	return append(net.IP(nil), ip.To4()...), nil
}

func IPv4Addresses(iface *net.Interface) ([]net.IP, error) {
	addrs, err := iface.Addrs()
	if err != nil {
		return nil, fmt.Errorf("read interface addresses: %w", err)
	}
	var result []net.IP
	for _, addr := range addrs {
		var value string
		switch typed := addr.(type) {
		case *net.IPNet:
			value = typed.IP.String()
		case *net.IPAddr:
			value = typed.IP.String()
		default:
			continue
		}
		ip, err := ParseIPv4(value)
		if err == nil {
			result = append(result, ip)
		}
	}
	return result, nil
}

func ContainsIPv4(addresses []net.IP, candidate net.IP) bool {
	v4 := candidate.To4()
	if v4 == nil {
		return false
	}
	for _, address := range addresses {
		if address.To4() != nil && address.To4().Equal(v4) {
			return true
		}
	}
	return false
}
