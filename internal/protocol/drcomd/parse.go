package drcomd

func ParseChallengeResponse(packet []byte) (ChallengeResponse, error) {
	if err := requireLength("challenge", packet, 24); err != nil {
		return ChallengeResponse{}, err
	}
	if packet[0] != 0x02 {
		return ChallengeResponse{}, unexpectedType("challenge", packet[0])
	}
	var response ChallengeResponse
	copy(response.Salt[:], packet[4:8])
	copy(response.ClientIP[:], packet[20:24])
	return response, nil
}

func ParseLoginResponse(packet []byte) (LoginResponse, error) {
	if err := requireLength("login", packet, 1); err != nil {
		return LoginResponse{}, err
	}
	switch packet[0] {
	case 0x04:
		if err := requireLength("login", packet, 39); err != nil {
			return LoginResponse{}, err
		}
		var response LoginResponse
		copy(response.Tail[:], packet[23:39])
		return response, nil
	case 0x05:
		if err := requireLength("login rejection", packet, 5); err != nil {
			return LoginResponse{}, err
		}
		return LoginResponse{}, classifyLoginRejection(packet[4])
	default:
		return LoginResponse{}, unexpectedType("login", packet[0])
	}
}

func ParseKeep38Response(packet []byte) (Keep38Response, error) {
	if err := requireLength("keep38", packet, 30); err != nil {
		return Keep38Response{}, err
	}
	if packet[0] != 0x07 {
		return Keep38Response{}, unexpectedType("keep38", packet[0])
	}
	var response Keep38Response
	copy(response.ObservedIP[:], packet[12:16])
	copy(response.KeepAliveVersion[:], packet[28:30])
	return response, nil
}

func ParseKeep40Type1Response(packet []byte) (Keep40Type1Response, error) {
	if err := requireLength("keep40 type 1", packet, 20); err != nil {
		return Keep40Type1Response{}, err
	}
	if packet[0] != 0x07 || packet[2] != 0x28 || packet[5] != 0x02 {
		return Keep40Type1Response{}, unexpectedType("keep40 type 1", packet[5])
	}
	var response Keep40Type1Response
	response.Sequence = packet[1]
	copy(response.Tail[:], packet[16:20])
	return response, nil
}

func ParseKeep40Type3Response(packet []byte) (Keep40Type3Response, error) {
	if err := requireLength("keep40 type 3", packet, 6); err != nil {
		return Keep40Type3Response{}, err
	}
	if packet[0] != 0x07 || packet[2] != 0x28 || packet[5] != 0x04 {
		return Keep40Type3Response{}, unexpectedType("keep40 type 3", packet[5])
	}
	return Keep40Type3Response{Sequence: packet[1]}, nil
}

func ParseLogoutResponse(packet []byte) error {
	if err := requireLength("logout", packet, 1); err != nil {
		return err
	}
	if packet[0] != 0x04 {
		return unexpectedType("logout", packet[0])
	}
	return nil
}

func requireLength(operation string, packet []byte, need int) error {
	if len(packet) < need {
		return &ProtocolError{Operation: operation, Kind: ErrorShortPacket, Need: need, Got: len(packet)}
	}
	return nil
}

func unexpectedType(operation string, packetType byte) error {
	return &ProtocolError{Operation: operation, Kind: ErrorUnexpectedType, Type: packetType}
}

func classifyLoginRejection(code byte) error {
	category := RejectionPolicy
	reason := "authentication policy rejected the request"
	switch code {
	case 0x02:
		category, reason = RejectionTransient, "authentication server is busy"
	case 0x03:
		category, reason = RejectionCredential, "credentials were rejected"
	case 0x04:
		reason = "account quota is exhausted"
	case 0x05:
		reason = "account is suspended"
	case 0x07:
		reason = "account IP policy mismatch"
	case 0x0b:
		reason = "account MAC policy mismatch"
	case 0x14:
		reason = "account has too many active IP addresses"
	case 0x15:
		reason = "client profile was rejected"
	case 0x16:
		reason = "account IP and MAC policy mismatch"
	case 0x17:
		reason = "network requires DHCP"
	default:
		category, reason = RejectionUnknown, "unknown authentication rejection"
	}
	return &LoginRejectedError{Code: code, Category: category, Reason: reason}
}
