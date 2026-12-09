package toolchain

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// registry helpers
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

// detect helpers
func canonical(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}

	return p
}

func under(path, prefix string) bool {
	prefix = filepath.Clean(prefix)
	return path == prefix || strings.HasPrefix(path, prefix+string(os.PathSeparator))
}

func underAny(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if under(path, prefix) {
			return true
		}
	}
	return false
}

func existing(paths []string) []string {
	var out []string
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			out = append(out, path)
		}
	}
	return out
}

func locateRoot(s Spec, bin, real string) string {
	if s.Locate != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5 * time.Second)
		defer cancel()
		//
		if r, err := s.Locate(ctx, bin); err == nil && r != "" {
			return canonical(r)
		}
	}

	if s.RootFromBin != nil {
		return s.RootFromBin(real)
	}

	return ""
}