package drcomd

import "testing"

func TestLoginChecksumStable(t *testing.T) {
	got := LoginChecksum([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	want := [4]byte{0xa0, 0xda, 0x0b, 0xdf}
	if got != want {
		t.Fatalf("LoginChecksum() = %x, want %x", got, want)
	}
}

func TestKeepAliveCRCStable(t *testing.T) {
	got := KeepAliveCRC([]byte{0, 1, 2, 3, 4, 5})
	want := [4]byte{0xaa, 0x81, 0x13, 0x00}
	if got != want {
		t.Fatalf("KeepAliveCRC() = %x, want %x", got, want)
	}
}

func TestChecksumsHandlePartialBlocks(t *testing.T) {
	_ = LoginChecksum([]byte{1})
	_ = KeepAliveCRC([]byte{1})
}
