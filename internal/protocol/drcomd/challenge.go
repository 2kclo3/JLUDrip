package drcomd

func BuildChallengeRequest(profile Profile, sequence byte, random [2]byte) []byte {
	packet := make([]byte, 20)
	packet[0] = 0x01
	packet[1] = sequence
	packet[2] = random[0]
	packet[3] = random[1]
	packet[4] = profile.ChallengeVersion
	return packet
}
