package sandbox_test

import (
	"context"
	j "jailit"
	"strings"
	"testing"

	"github.com/thero-sgit/glyn/internal/sandbox"
)

func setup(t *testing.T) j.Sandbox {
	t.Helper()
	sb, err := j.New()
	if err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if err := sb.Check(context.Background()); err != nil {
		t.Skipf("sandbox check failed: %v", err)
	}

	return sb
}

func run(t *testing.T, sb j.Sandbox, pol j.Policy, cmd string) j.Result {
	t.Helper()
	res, err := sb.Run(context.Background(), pol, cmd)
	if err != nil {
		t.Fatalf("Run setup error: %v", err)
	}

	return res
}

func getDefaultPolicy(t *testing.T) j.Policy {
	t.Helper()
	pol, _, err := sandbox.DefaultPolicy(t.TempDir())
	if err != nil {
		t.Fatalf("Policy setup error: %v", err)
	}

	return pol
}

func TestDefaultPolicyWorks(t *testing.T) {
	sb, pol := setup(t), getDefaultPolicy(t)
	res := run(t, sb, pol, "echo hi")
	if res.ExitCode != 0 || strings.TrimSpace(string(res.Stdout)) != "hi" {
		t.Fatalf("got %+v", res)
	}
}

func TestDefaultRustInstalled(t *testing.T) {
	sb, pol := setup(t), getDefaultPolicy(t)
	res := run(t, sb, pol, "cargo --version")
	stdout := strings.TrimSpace(string(res.Stdout))
	if res.ExitCode != 0 || !strings.HasPrefix(stdout, "cargo ") {
		t.Fatalf(
			"cargo --version: got exit code %d, stdout %q, stderr %q; want exit code 0 and stdout starting with %q",
			res.ExitCode,
			stdout,
			string(res.Stderr),
			"cargo ",
		)
	}
}