package drcomd

func BuildKeep38Request(md5a Digest, tail Tail1, random [2]byte) []byte {
	packet := make([]byte, 38)
	packet[0] = 0xff
	copy(packet[1:17], md5a[:])
	copy(packet[20:36], tail[:])
	packet[36] = random[0]
	packet[37] = random[1]
	return packet
}

func BuildKeep40ExtraRequest(sequence byte, random [2]byte) []byte {
	return buildKeep40(sequence, 0x01, Version{0x0f, 0x27}, random, Tail2{})
}

func BuildKeep40Type1Request(sequence byte, version Version, random [2]byte, tail Tail2) []byte {
	return buildKeep40(sequence, 0x01, version, random, tail)
}

func BuildKeep40Type3Request(sequence byte, version Version, random [2]byte, tail Tail2, clientIP IPv4) []byte {
	packet := buildKeep40(sequence, 0x03, version, random, tail)
	crcInput := make([]byte, 0, 28)
	crcInput = append(crcInput, packet[:24]...)
	crcInput = append(crcInput, clientIP[:]...)
	crc := KeepAliveCRC(crcInput)
	copy(packet[24:28], crc[:])
	copy(packet[28:32], clientIP[:])
	return packet
}

func buildKeep40(sequence, packetType byte, version Version, random [2]byte, tail Tail2) []byte {
	packet := make([]byte, 40)
	packet[0] = 0x07
	packet[1] = sequence
	packet[2], packet[3], packet[4] = 0x28, 0x00, 0x0b
	packet[5] = packetType
	copy(packet[6:8], version[:])
	packet[8] = random[0]
	packet[9] = random[1]
	copy(packet[16:20], tail[:])
	return packet
}
