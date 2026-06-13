package session

import (
	"fmt"

	"github.com/2kclo3/JLUDrip/internal/retry"
)

type ConfigError struct {
	Field string
}

func (e *ConfigError) Error() string {
	return fmt.Sprintf("invalid session configuration: %s", e.Field)
}

type Error struct {
	Class retry.Class
	Err   error
}

func (e *Error) Error() string {
	return fmt.Sprintf("session stopped after %s error", e.Class)
}

func (e *Error) Unwrap() error {
	return e.Err
}
