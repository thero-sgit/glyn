package sandbox

import (
	"fmt"
	j "jailit"
	"os"
	"path/filepath"
	"time"
	"github.com/thero-sgit/glyn/internal/sandbox/toolchain"
)

func userCache() (string, error) {
	c, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}

	return c, err
}

func persistantSandboxCacheDir() (string, error) {
	usrCache, err := userCache()
	if err != nil {
		return "", err
	}
	cache := filepath.Join(usrCache, "glyn-sandbox")
	for _, d := range []string{
		"home", "tmp",
		"cargo", // rust
		"npm", // node
		"pycache", "pip", // python
	} {
		if err := os.MkdirAll(filepath.Join(cache, d), 0o755); err != nil {
			return "", fmt.Errorf("create cache dir %s: %w", d, err)
		}
	}
	if cache, err = filepath.EvalSymlinks(cache); err != nil {
		return "", err
	}

	return cache, nil
}

func DefaultPolicy(workspace string) (j.Policy, []toolchain.Resolved, error) {
	ws, err := filepath.Abs(workspace)
	if err != nil {
		return j.Policy{}, nil, err
	}

	if ws, err = filepath.EvalSymlinks(ws); err != nil {
		return j.Policy{}, nil, fmt.Errorf("workspace: %w", err)
	}

	if st, err := os.Stat(ws); err != nil || !st.IsDir() {
		return j.Policy{}, nil, fmt.Errorf("workspace: %q is not a directory", ws)
	}

	home, _ := os.UserHomeDir()
	if ws == "/" || ws == home {
		return j.Policy{}, nil, fmt.Errorf("refusing to use %q as sandbox workspace", ws)
	}

	//
	cache, err := persistantSandboxCacheDir()
	if err != nil {
		return j.Policy{}, nil, err
	}

	//
	var deny []string
	for _, rel := range []string{".git/hooks", ".git/config"} {
		p := filepath.Join(ws, rel)
		if _, err := os.Stat(p); err == nil {
			deny = append(deny, p)
		}
	}

	//
	pol := j.Policy {
		Workspace: workspace,
		ReadWrite: []string{cache},
		DenyWrite: deny,
		Env: []string{
			"HOME=" + filepath.Join(cache, "home"),
			"TEMPDIR=" + filepath.Join(cache, "tmp"),
			"LANG=C.UTF-8",
			"TERM=dumb",
			"CI=1",
			"GIT_TERMINAL_PROMPT=0",
			"GIT_CONFIG_NOSYSTEM=1",
		},
		AllowNet: false,
		Timeout: 2 * time.Minute,
		MaxOutput: 16 * 1024,
	}

	found := toolchain.DetectAll(cache, toolchain.DefaultSystemPrefixes())
	toolchain.Apply(&pol, found)

	return pol, found, nil
}