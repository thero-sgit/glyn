package toolchain

import (
	"os"
	"path/filepath"
)

func twoUp(bin string) string {
	return filepath.Dir(filepath.Dir(bin))
}

func rustupHome() string {
	if h := os.Getenv("RUSTUP_HOME"); h != "" {
		return h
	}

	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".rustup")
}