package retry

import (
	"context"
	"errors"

	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/transport"
)

type Class string

const (
	ClassCanceled   Class = "canceled"
	ClassAuthReject Class = "auth_reject"
	ClassCredential Class = "credential"
	ClassPolicy     Class = "policy"
	ClassTransient  Class = "transient"
	ClassProtocol   Class = "protocol"
	ClassInternal   Class = "internal"
)

func Classify(err error) Class {
	if err == nil {
		return ClassInternal
	}
	if errors.Is(err, context.Canceled) {
		return ClassCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ClassTransient
	}
	var rejected *drcomd.LoginRejectedError
	if errors.As(err, &rejected) {
		switch rejected.Category {
		case drcomd.RejectionCredential:
			return ClassAuthReject
		case drcomd.RejectionTransient:
			return ClassTransient
		default:
			return ClassPolicy
		}
	}
	var protocolErr *drcomd.ProtocolError
	if errors.As(err, &protocolErr) {
		return ClassProtocol
	}
	var transportErr *transport.OpError
	if errors.As(err, &transportErr) {
		return ClassTransient
	}
	return ClassInternal
}
