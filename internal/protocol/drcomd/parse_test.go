package drcomd

import (
	"errors"
	"testing"
)

func TestParseSyntheticResponses(t *testing.T) {
	challenge := make([]byte, 76)
	challenge[0] = 0x02
	copy(challenge[4:8], []byte{1, 2, 3, 4})
	copy(challenge[20:24], []byte{192, 0, 2, 10})
	if _, err := ParseChallengeResponse(challenge); err != nil {
		t.Fatal(err)
	}

	login := make([]byte, 39)
	login[0] = 0x04
	copy(login[23:39], []byte{1, 2, 3, 4})
	if _, err := ParseLoginResponse(login); err != nil {
		t.Fatal(err)
	}

	keep38 := make([]byte, 30)
	keep38[0] = 0x07
	copy(keep38[28:30], []byte{0xdc, 0x02})
	if _, err := ParseKeep38Response(keep38); err != nil {
		t.Fatal(err)
	}

	type1 := make([]byte, 20)
	type1[0], type1[2], type1[5] = 0x07, 0x28, 0x02
	if _, err := ParseKeep40Type1Response(type1); err != nil {
		t.Fatal(err)
	}

	type3 := []byte{0x07, 0x02, 0x28, 0x00, 0x0b, 0x04}
	if _, err := ParseKeep40Type3Response(type3); err != nil {
		t.Fatal(err)
	}
	if err := ParseLogoutResponse([]byte{0x04}); err != nil {
		t.Fatal(err)
	}
}

func TestShortPacketsReturnStructuredErrors(t *testing.T) {
	parsers := []func([]byte) error{
		func(data []byte) error { _, err := ParseChallengeResponse(data); return err },
		func(data []byte) error { _, err := ParseLoginResponse(data); return err },
		func(data []byte) error { _, err := ParseKeep38Response(data); return err },
		func(data []byte) error { _, err := ParseKeep40Type1Response(data); return err },
		func(data []byte) error { _, err := ParseKeep40Type3Response(data); return err },
		ParseLogoutResponse,
	}
	for _, parse := range parsers {
		err := parse(nil)
		var protocolErr *ProtocolError
		if !errors.As(err, &protocolErr) || protocolErr.Kind != ErrorShortPacket {
			t.Fatalf("short packet error = %v", err)
		}
	}
}

func TestLoginRejectionClassification(t *testing.T) {
	packet := []byte{0x05, 0, 0, 0, 0x03}
	_, err := ParseLoginResponse(packet)
	var rejected *LoginRejectedError
	if !errors.As(err, &rejected) {
		t.Fatalf("error = %v", err)
	}
	if rejected.Category != RejectionCredential {
		t.Fatalf("category = %s", rejected.Category)
	}
}

func TestUnknownResponseTypeRejected(t *testing.T) {
	_, err := ParseChallengeResponse(make([]byte, 24))
	var protocolErr *ProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Kind != ErrorUnexpectedType {
		t.Fatalf("error = %v", err)
	}
}

func FuzzResponseParsers(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x04})
	f.Add(make([]byte, 40))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ParseChallengeResponse(data)
		_, _ = ParseLoginResponse(data)
		_, _ = ParseKeep38Response(data)
		_, _ = ParseKeep40Type1Response(data)
		_, _ = ParseKeep40Type3Response(data)
		_ = ParseLogoutResponse(data)
	})
}
