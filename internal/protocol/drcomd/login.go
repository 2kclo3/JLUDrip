package drcomd

import "fmt"

type LoginRequest struct {
	Username string
	Password string
	Salt     Salt
	MAC      MAC
	ClientIP IPv4
	Hostname string
	OSInfo   string
	Random   [2]byte
}

func BuildLoginRequest(profile Profile, request LoginRequest) ([]byte, Digest, error) {
	if err := validateCredential(request.Username, "username", 36); err != nil {
		return nil, Digest{}, err
	}
	if err := validateCredential(request.Password, "password", 16); err != nil {
		return nil, Digest{}, err
	}
	if !isASCII(request.Hostname) || len(request.Hostname) > 32 {
		return nil, Digest{}, fmt.Errorf("hostname must contain at most 32 ASCII bytes")
	}
	if !isASCII(request.OSInfo) || len(request.OSInfo) > 55 {
		return nil, Digest{}, fmt.Errorf("os_info must contain at most 55 ASCII bytes")
	}

	password := []byte(request.Password)
	passwordLength := len(password)
	packetLength := 334 + ((passwordLength-1)/4)*4
	packet := make([]byte, packetLength)
	packet[0], packet[1], packet[2] = 0x03, 0x01, 0x00
	packet[3] = byte(len(request.Username) + 20)

	md5a := MD5Digest([]byte{0x03, 0x01}, request.Salt[:], password)
	copy(packet[4:20], md5a[:])
	if err := putFixedASCII(packet[20:56], request.Username, "username"); err != nil {
		return nil, Digest{}, err
	}
	packet[56] = profile.ControlCheckStatus
	packet[57] = profile.AdapterNum
	xorMAC := XORPasswordDigestMAC(md5a, request.MAC)
	copy(packet[58:64], xorMAC[:])

	md5b := MD5Digest([]byte{0x01}, password, request.Salt[:], []byte{0, 0, 0, 0})
	copy(packet[64:80], md5b[:])
	packet[80] = 0x01
	copy(packet[81:85], request.ClientIP[:])
	md5cInput := make([]byte, 0, 101)
	md5cInput = append(md5cInput, packet[:97]...)
	md5cInput = append(md5cInput, 0x14, 0x00, 0x07, 0x0b)
	md5c := MD5Digest(md5cInput)
	copy(packet[97:105], md5c[:8])
	packet[105] = profile.IPDog
	if err := putFixedASCII(packet[110:142], request.Hostname, "hostname"); err != nil {
		return nil, Digest{}, err
	}
	copy(packet[142:146], []byte{10, 10, 10, 10})
	copy(packet[162:182], profile.OSVersionInfo[:])
	copy(packet[182:191], profile.DrCOMHeader[:])
	if err := putFixedASCII(packet[191:246], request.OSInfo, "os_info"); err != nil {
		return nil, Digest{}, err
	}
	copy(packet[246:286], profile.ClientIdentifier[:])
	copy(packet[310:312], profile.AuthVersion[:])
	packet[312] = 0x00
	packet[313] = byte(passwordLength)
	ror, err := RORPassword(md5a, request.Password)
	if err != nil {
		return nil, Digest{}, err
	}
	copy(packet[314:314+passwordLength], ror)
	packet[314+passwordLength] = 0x02
	packet[315+passwordLength] = 0x0c

	checksumInput := make([]byte, 0, 322+passwordLength)
	checksumInput = append(checksumInput, packet[:316+passwordLength]...)
	checksumInput = append(checksumInput, 0x01, 0x26, 0x07, 0x11, 0x00, 0x00)
	checksumInput = append(checksumInput, request.MAC[:]...)
	checksum := LoginChecksum(checksumInput)
	copy(packet[316+passwordLength:320+passwordLength], checksum[:])
	copy(packet[322+passwordLength:328+passwordLength], request.MAC[:])

	zeroCount := (4 - passwordLength%4) % 4
	randomOffset := 328 + passwordLength + zeroCount
	if randomOffset+2 != len(packet) {
		return nil, Digest{}, fmt.Errorf("login packet length invariant failed")
	}
	packet[randomOffset] = request.Random[0]
	packet[randomOffset+1] = request.Random[1]
	return packet, md5a, nil
}
