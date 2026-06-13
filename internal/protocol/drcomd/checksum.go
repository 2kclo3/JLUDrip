package drcomd

import "encoding/binary"

func LoginChecksum(data []byte) [4]byte {
	value := uint32(1234)
	for offset := 0; offset < len(data); offset += 4 {
		var block [4]byte
		copy(block[:], data[offset:min(offset+4, len(data))])
		value ^= binary.LittleEndian.Uint32(block[:])
	}
	value *= 1968
	var result [4]byte
	binary.LittleEndian.PutUint32(result[:], value)
	return result
}

func KeepAliveCRC(data []byte) [4]byte {
	var value uint16
	for offset := 0; offset < len(data); offset += 2 {
		var block [2]byte
		copy(block[:], data[offset:min(offset+2, len(data))])
		value ^= binary.LittleEndian.Uint16(block[:])
	}
	resultValue := uint32(value) * 711
	var result [4]byte
	binary.LittleEndian.PutUint32(result[:], resultValue)
	return result
}
