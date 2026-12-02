// Package config resolves ferry's on-disk locations (config dir, identity,
// trust store) and user settings such as device name, listen port and
// download directory.
//
// Suggested location: os.UserConfigDir()/ferry
//
// Milestone: M3-M4. Plan: docs/plan/01-architecture.md
package config

import (
	"os"
	"path/filepath"
)

func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "ferry")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func DeviceName(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	return os.Hostname()
}
