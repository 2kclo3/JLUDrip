package drcomd

import (
	"crypto/md5"
	"fmt"
)

func MD5Digest(parts ...[]byte) Digest {
	h := md5.New()
	for _, part := range parts {
		_, _ = h.Write(part)
	}
	var result Digest
	copy(result[:], h.Sum(nil))
	return result
}

func RORPassword(digest Digest, password string) ([]byte, error) {
	if err := validateCredential(password, "password", len(digest)); err != nil {
		return nil, err
	}
	result := make([]byte, len(password))
	for i := range password {
		value := digest[i] ^ password[i]
		result[i] = value<<3 | value>>5
	}
	return result, nil
}

func XORPasswordDigestMAC(digest Digest, mac MAC) [6]byte {
	var result [6]byte
	for i := range result {
		result[i] = digest[i] ^ mac[i]
	}
	return result
}

func requireDigest(value []byte, field string) (Digest, error) {
	if len(value) != 16 {
		return Digest{}, fmt.Errorf("%s must be exactly 16 bytes", field)
	}
	return Digest(value), nil
}
