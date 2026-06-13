package transport

import (
	"errors"
	"fmt"
	"net"
)

type ErrorKind string

const (
	ErrorTimeout ErrorKind = "timeout"
	ErrorNetwork ErrorKind = "network"
	ErrorClosed  ErrorKind = "closed"
)

type OpError struct {
	Operation string
	Kind      ErrorKind
	Err       error
}

func (e *OpError) Error() string {
	return fmt.Sprintf("UDP %s failed: %s", e.Operation, e.Kind)
}

func (e *OpError) Unwrap() error {
	return e.Err
}

func wrapError(operation string, err error) error {
	if err == nil {
		return nil
	}
	kind := ErrorNetwork
	if errors.Is(err, net.ErrClosed) {
		kind = ErrorClosed
	} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		kind = ErrorTimeout
	}
	return &OpError{Operation: operation, Kind: kind, Err: err}
}
