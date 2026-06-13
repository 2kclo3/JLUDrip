package drcomd

import (
	"encoding/hex"
	"testing"
)

func TestMD5Digest(t *testing.T) {
	digest := MD5Digest([]byte("a"), []byte("bc"))
	if got := hex.EncodeToString(digest[:]); got != "900150983cd24fb0d6963f7d28e17f72" {
		t.Fatalf("MD5Digest() = %s", got)
	}
}

func TestRORPassword(t *testing.T) {
	digest := MD5Digest([]byte("abc"))
	got, err := RORPassword(digest, "test")
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x27, 0x23, 0x19, 0x67}
	if string(got) != string(want) {
		t.Fatalf("RORPassword() = %x, want %x", got, want)
	}
}

func TestRORPasswordRejectsOversizedInput(t *testing.T) {
	if _, err := RORPassword(Digest{}, "12345678901234567"); err == nil {
		t.Fatal("oversized password accepted")
	}
}

func TestParseAddressBytes(t *testing.T) {
	if _, err := ParseMAC("02:00:00:00:00:01"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseIPv4("192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseMAC("invalid"); err == nil {
		t.Fatal("invalid MAC accepted")
	}
	if _, err := ParseIPv4("invalid"); err == nil {
		t.Fatal("invalid IPv4 accepted")
	}
}
