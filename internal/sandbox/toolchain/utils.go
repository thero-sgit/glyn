package toolchain

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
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

type askOpts struct {
	Env     []string      // nil = inherit the host environment
	Dir     string        // working directory, "" = current
	Timeout time.Duration // 0 = 5s
	MaxOut  int           // bytes kept per stream, 0 = 64 KB
}


type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}


func ask(ctx context.Context, o askOpts, bin string, args ...string) (string, error) {
	if o.Timeout == 0 {
		o.Timeout = 5 * time.Second
	}
	if o.MaxOut == 0 {
		o.MaxOut = 64 << 10
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = o.Dir
	if o.Env != nil {
		cmd.Env = o.Env
	}
	cmd.WaitDelay = time.Second

	stdout, stderr := &capped{max: o.MaxOut}, &capped{max: 2048}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("%s: timed out after %s", bin, o.Timeout)
		}
		if msg := strings.TrimSpace(stderr.buf.String()); msg != "" {
			return "", fmt.Errorf("%s: %w: %s", bin, err, msg)
		}
		return "", fmt.Errorf("%s: %w", bin, err)
	}

	out := strings.TrimSpace(stdout.buf.String())
	if out == "" {
		return "", fmt.Errorf("%s: empty output", bin)
	}
	return out, nil
}


func askPath(ctx context.Context, o askOpts, bin string, args ...string) (string, error) {
	out, err := ask(ctx, o, bin, args...)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(out) {
		return "", fmt.Errorf("%s: expected an absolute path, got %q", bin, out)
	}
	return out, nil
}