package logging

import (
	"io"
	"log/slog"
)

type Logger struct {
	inner *slog.Logger
}

func New(w io.Writer, level slog.Level) *Logger {
	handler := slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})
	return &Logger{inner: slog.New(handler)}
}

func NewJSON(w io.Writer, level slog.Level) *Logger {
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level})
	return &Logger{inner: slog.New(handler)}
}

func (l *Logger) Info(message string, args ...any) {
	l.inner.Info(message, args...)
}

func (l *Logger) Error(message string, args ...any) {
	l.inner.Error(message, args...)
}
