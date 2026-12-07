//go:build !linux

package config

import "os"

func lockMountedSettings(_ *os.File) error { return nil }
