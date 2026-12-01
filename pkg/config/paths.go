package config

import (
	"os"
	"path/filepath"
)

// DefaultDir is the user configuration directory ReviewBot keeps its files
// in: the OS config dir (e.g. ~/.config/reviewbot or
// ~/Library/Application Support/reviewbot), else ~/.config/reviewbot.
func DefaultDir() (string, error) {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "reviewbot"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "reviewbot"), nil
}

// CacheDir is where ReviewBot keeps disposable files, such as the empty
// working directory local agent tools run in.
func CacheDir() (string, error) {
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "reviewbot"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cache", "reviewbot"), nil
}
