package drcomd

import "fmt"

type Salt [4]byte
type Digest [16]byte
type Tail1 [16]byte
type Tail2 [4]byte
type IPv4 [4]byte
type MAC [6]byte
type Version [2]byte

type ErrorKind string

const (
	ErrorShortPacket    ErrorKind = "short_packet"
	ErrorUnexpectedType ErrorKind = "unexpected_type"
	ErrorRejected       ErrorKind = "rejected"
	ErrorInvalidField   ErrorKind = "invalid_field"
)

type ProtocolError struct {
	Operation string
	Kind      ErrorKind
	Need      int
	Got       int
	Type      byte
}

func (e *ProtocolError) Error() string {
	switch e.Kind {
	case ErrorShortPacket:
		return fmt.Sprintf("%s response is too short: need at least %d bytes, got %d", e.Operation, e.Need, e.Got)
	case ErrorUnexpectedType:
		return fmt.Sprintf("%s response has unexpected message type 0x%02x", e.Operation, e.Type)
	default:
		return fmt.Sprintf("%s protocol error: %s", e.Operation, e.Kind)
	}
}

type RejectionCategory string

const (
	RejectionCredential RejectionCategory = "credential"
	RejectionPolicy     RejectionCategory = "policy"
	RejectionTransient  RejectionCategory = "transient"
	RejectionUnknown    RejectionCategory = "unknown"
)

type LoginRejectedError struct {
	Code     byte
	Category RejectionCategory
	Reason   string
}

func (e *LoginRejectedError) Error() string {
	return fmt.Sprintf("login rejected: %s (code 0x%02x)", e.Reason, e.Code)
}

type ChallengeResponse struct {
	Salt     Salt
	ClientIP IPv4
}

type LoginResponse struct {
	Tail Tail1
}

type Keep38Response struct {
	KeepAliveVersion Version
	ObservedIP       IPv4
}

type Keep40Type1Response struct {
	Sequence byte
	Tail     Tail2
}

type Keep40Type3Response struct {
	Sequence byte
}
