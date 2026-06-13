package drcomd

import "testing"

func syntheticLoginRequest(t *testing.T) LoginRequest {
	t.Helper()
	mac, err := ParseMAC("02:00:00:00:00:01")
	if err != nil {
		t.Fatal(err)
	}
	ip, err := ParseIPv4("192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	return LoginRequest{
		Username: "demo_user",
		Password: "testpass",
		Salt:     Salt{1, 2, 3, 4},
		MAC:      mac,
		ClientIP: ip,
		Hostname: "synthetic-host",
		OSInfo:   "Linux",
		Random:   [2]byte{0xaa, 0x55},
	}
}

func TestBuildChallengeRequest(t *testing.T) {
	packet := BuildChallengeRequest(DefaultUnverifiedProfile(), 0x02, [2]byte{0x11, 0x22})
	if len(packet) != 20 {
		t.Fatalf("challenge length = %d", len(packet))
	}
	if packet[0] != 0x01 || packet[1] != 0x02 || packet[4] != 0x6a {
		t.Fatalf("unexpected challenge header")
	}
}

func TestBuildLoginRequest(t *testing.T) {
	profile := DefaultUnverifiedProfile()
	request := syntheticLoginRequest(t)
	packet, md5a, err := BuildLoginRequest(profile, request)
	if err != nil {
		t.Fatal(err)
	}
	if len(packet) != 338 {
		t.Fatalf("login length = %d, want 338", len(packet))
	}
	if packet[0] != 0x03 || packet[1] != 0x01 || packet[3] != byte(len(request.Username)+20) {
		t.Fatal("unexpected login header")
	}
	if string(packet[20:20+len(request.Username)]) != request.Username {
		t.Fatal("username field is misplaced")
	}
	if packet[56] != profile.ControlCheckStatus || packet[57] != profile.AdapterNum {
		t.Fatal("profile fields are misplaced")
	}
	if IPv4(packet[81:85]) != request.ClientIP {
		t.Fatal("client IP field is misplaced")
	}
	if Version(packet[310:312]) != profile.AuthVersion {
		t.Fatal("auth version field is misplaced")
	}
	if packet[313] != byte(len(request.Password)) {
		t.Fatal("password length field is misplaced")
	}
	if Digest(packet[4:20]) != md5a {
		t.Fatal("md5a field is misplaced")
	}
}

func TestBuildLoginRejectsOversizedCredential(t *testing.T) {
	request := syntheticLoginRequest(t)
	request.Password = "12345678901234567"
	if _, _, err := BuildLoginRequest(DefaultUnverifiedProfile(), request); err == nil {
		t.Fatal("oversized password accepted")
	}
}

func TestKeepAliveAndLogoutLengths(t *testing.T) {
	profile := DefaultUnverifiedProfile()
	login := syntheticLoginRequest(t)
	_, md5a, err := BuildLoginRequest(profile, login)
	if err != nil {
		t.Fatal(err)
	}
	tail1 := Tail1{1, 2, 3, 4}
	tail2 := Tail2{5, 6, 7, 8}
	if got := len(BuildKeep38Request(md5a, tail1, [2]byte{1, 2})); got != 38 {
		t.Fatalf("keep38 length = %d", got)
	}
	if got := len(BuildKeep40ExtraRequest(0, [2]byte{1, 2})); got != 40 {
		t.Fatalf("keep40 extra length = %d", got)
	}
	if got := len(BuildKeep40Type1Request(1, profile.InitialKeepAliveVer, [2]byte{1, 2}, tail2)); got != 40 {
		t.Fatalf("keep40 type 1 length = %d", got)
	}
	type3 := BuildKeep40Type3Request(2, profile.InitialKeepAliveVer, [2]byte{1, 2}, tail2, login.ClientIP)
	if len(type3) != 40 || type3[5] != 0x03 {
		t.Fatal("unexpected keep40 type 3 packet")
	}
	logout, err := BuildLogoutRequest(profile, LogoutRequest{
		Username: login.Username,
		Password: login.Password,
		Salt:     login.Salt,
		MAC:      login.MAC,
		Tail:     tail1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(logout) != 80 || logout[0] != 0x06 {
		t.Fatalf("unexpected logout packet")
	}
}
