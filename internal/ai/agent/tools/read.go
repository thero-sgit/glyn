package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/thero-sgit/glyn/internal/common"
	"github.com/thero-sgit/glyn/internal/config"
)

type ReadFile struct {
	root string
}

func ReadFileTool() ReadFile {
	return ReadFile{
		root: config.Config.WorkingDir,
	}
}

func (r ReadFile) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var rArgs readArgs
	if err := json.Unmarshal(args, &rArgs); err != nil {
		return "", err
	}

	//
	path := strings.TrimSpace(rArgs.Path)
	path = strings.TrimPrefix(path, "@")
	abs, err := common.SafePath(r.root, path)
	if err != nil {
		return "", err
	}

	//
	file, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	defer file.Close()

	//
	f, err := common.BinaryCheck(file)
	if err != nil {
		return "", err
	}
	file = f

	//
	var builder strings.Builder
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	line, shown := 0, 0
	lineLimitReached := false
	for scanner.Scan() {
		line++
		if line < rArgs.Offset {
			continue
		}

		if shown >= rArgs.Limit {
			lineLimitReached = true
			continue
		}

		text := scanner.Text()
		if len(text) > 500 {
			text = text[:500] + "..."
		}
		fmt.Fprintf(&builder, "%6d  %s\n", line, text)
		shown++
	}

	if err := scanner.Err(); err != nil {
		return WrapToolResult(r.Name(), builder.String()), err
	}
	if lineLimitReached {
		fmt.Fprintf(
			&builder,
			"... truncated, file has %d lines total. Use offset=%d to read more.\n",
			line, rArgs.Offset+shown,
		)
	}

	s := builder.String()
	cut := common.Truncate(s, 20_000)

	return WrapToolResult(
		r.Name(),
		cut+fmt.Sprintf(
			"\n\n[output truncated: showed %d of %d bytes; file has %d lines total. Narrow your search or read a smaller range.]",
			len(cut), len(s), line,
		),
	), nil
}

func (r ReadFile) Schema() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "read_file",
			"description": "Read file of given path",

			"parameters": map[string]any{
				"type": "object",

				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "The path of file to read",
					},

					"offset": map[string]any{
						"type":        "integer",
						"description": "line in file to start from (1-based start line)",
					},

					"limit": map[string]any{
						"type":        "integer",
						"description": "line in file to stop at",
					},
				},

				"required": []string{"path", "offset", "limit"},
			},
		},
	}
}

func (r ReadFile) Name() string { return "read_file" }

// ---
type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func StubReadFileResult(result string, args ...string) string {
	result, ok := TrimWrap("<tool_results:read_file>", result)
	if !ok {
		return "stub_generation_failed..."
	}
	stub := common.Truncate(result, 25) + "\n\t... stubbed."
	if path := stubStringArg(args, "path"); path != "" {
		return fmt.Sprintf("[read_file: path=%s]\n%s", path, stub)
	}
	return stub
}
