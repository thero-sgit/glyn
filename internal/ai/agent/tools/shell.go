package tools

import (
	"context"
	"encoding/json"
	"fmt"
	jailit "jailit"
)

type Shell struct {
	sb  jailit.Sandbox
	pol *jailit.Policy
}

func NewShellTool(sb jailit.Sandbox, pol *jailit.Policy) Shell {
 	return Shell{sb : sb, pol: pol}
}

func (s Shell) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var sArgs shellArgs
	if err := json.Unmarshal(args, &sArgs); err != nil {
		return "", err
	}

	output, err := s.sb.Run(ctx, *s.pol, sArgs.Cmd)
	if err != nil {
		return "", err
	}

	outHeader := fmt.Sprintf("env=%v exit=%d timeout=%v\n", err, output.ExitCode, output.TimedOut)
	stdout := fmt.Sprintf("stdout:\n%s\nstderr:\n%s\n", output.Stdout, output.Stderr)

	return WrapToolResult(s.Name(), outHeader + stdout), nil
}

func (s Shell) Schema() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "shell",
			"description": "Run shell commands",

			"parameters": map[string]any{
				"type": "object",

				"properties": map[string]any{
					"cmd": map[string]any{
						"type":        "string",
						"description": "The shell command to run.",
					},
				},

				"required": []string{"cmd"},
			},
		},
	}
}

func (s Shell) Name() string {
	return "shell"
}

// ---
type shellArgs struct {
	Cmd   string `json:"cmd"`
}