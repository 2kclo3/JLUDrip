package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg := Default()
	decoder := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, decodeError(path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate config %s: %w", path, err)
	}
	return cfg, nil
}

func decodeError(path string, err error) error {
	var unknown *toml.StrictMissingError
	if errors.As(err, &unknown) && len(unknown.Errors) > 0 {
		fields := make([]string, 0, len(unknown.Errors))
		for i := range unknown.Errors {
			item := &unknown.Errors[i]
			line, column := item.Position()
			key := strings.Join([]string(item.Key()), ".")
			if key == "" {
				key = "<unknown>"
			}
			fields = append(fields, fmt.Sprintf("unknown field %s at %s:%d:%d", key, path, line, column))
		}
		return errors.New(strings.Join(fields, "; "))
	}

	var decode *toml.DecodeError
	if errors.As(err, &decode) {
		line, column := decode.Position()
		message := strings.TrimPrefix(decode.Error(), "toml: ")
		return fmt.Errorf("decode TOML config %s:%d:%d: %s", path, line, column, message)
	}
	return fmt.Errorf("decode TOML config %s: unsupported decoder error", path)
}

func PermissionWarning(path string) string {
	info, err := os.Stat(path)
	if err != nil || info.Mode()&0o077 == 0 {
		return ""
	}
	return "configuration file permissions are broader than 0600"
}
