package netinfo

import (
	"net"
	"testing"
)

func TestParseIPv4(t *testing.T) {
	ip, err := ParseIPv4("192.0.2.10")
	if err != nil || len(ip) != 4 {
		t.Fatalf("ParseIPv4() = %v, %v", ip, err)
	}
	for _, value := range []string{"", "2001:db8::1", "999.1.1.1"} {
		if _, err := ParseIPv4(value); err == nil {
			t.Fatalf("ParseIPv4(%q) succeeded", value)
		}
	}
}

func TestParseMAC(t *testing.T) {
	mac, err := ParseMAC("02:00:00:00:00:01")
	if err != nil || len(mac) != 6 {
		t.Fatalf("ParseMAC() = %v, %v", mac, err)
	}
	if _, err := ParseMAC("not-a-mac"); err == nil {
		t.Fatal("invalid MAC accepted")
	}
}

func TestResolveBindIPv4(t *testing.T) {
	first := net.IPv4(192, 0, 2, 10).To4()
	second := net.IPv4(198, 51, 100, 20).To4()
	info := Info{IPv4: []net.IP{first}}
	if _, err := ResolveBindIPv4(info, "auto"); err != nil {
		t.Fatalf("auto bind failed: %v", err)
	}
	if _, err := ResolveBindIPv4(info, "198.51.100.20"); err == nil {
		t.Fatal("address not on interface accepted")
	}
	info.IPv4 = append(info.IPv4, second)
	if _, err := ResolveBindIPv4(info, "auto"); err == nil {
		t.Fatal("ambiguous auto bind accepted")
	}
}

func TestResolveBindIPv4PreservesHostAddress(t *testing.T) {
	host, network, err := net.ParseCIDR("10.67.18.6/17")
	if err != nil {
		t.Fatal(err)
	}
	if network.String() != "10.67.0.0/17" {
		t.Fatalf("network = %s", network)
	}
	info := Info{IPv4: []net.IP{host}}
	resolved, err := ResolveBindIPv4(info, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if !resolved.Equal(host) || resolved.String() != "10.67.18.6" {
		t.Fatalf("resolved bind IP = %s", resolved)
	}
}

func TestInspectLoopbackWhenAvailable(t *testing.T) {
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Skipf("interfaces unavailable: %v", err)
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback == 0 {
			continue
		}
		if _, err := Inspect(iface.Name); err != nil {
			t.Fatalf("Inspect(%q): %v", iface.Name, err)
		}
		return
	}
	t.Skip("no loopback interface with a 6-byte hardware address")
}
