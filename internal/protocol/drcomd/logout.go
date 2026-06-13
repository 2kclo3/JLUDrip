package drcomd

type LogoutRequest struct {
	Username string
	Password string
	Salt     Salt
	MAC      MAC
	Tail     Tail1
}

func BuildLogoutRequest(profile Profile, request LogoutRequest) ([]byte, error) {
	if err := validateCredential(request.Username, "username", 36); err != nil {
		return nil, err
	}
	if err := validateCredential(request.Password, "password", 16); err != nil {
		return nil, err
	}
	packet := make([]byte, 80)
	packet[0], packet[1], packet[2] = 0x06, 0x01, 0x00
	packet[3] = byte(len(request.Username) + 20)
	digest := MD5Digest([]byte{0x06, 0x01}, request.Salt[:], []byte(request.Password))
	copy(packet[4:20], digest[:])
	if err := putFixedASCII(packet[20:56], request.Username, "username"); err != nil {
		return nil, err
	}
	packet[56] = profile.ControlCheckStatus
	packet[57] = profile.AdapterNum
	xorMAC := XORPasswordDigestMAC(digest, request.MAC)
	copy(packet[58:64], xorMAC[:])
	copy(packet[64:80], request.Tail[:])
	return packet, nil
}
