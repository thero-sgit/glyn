package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/thero-sgit/glyn/internal/common"
	"github.com/thero-sgit/glyn/internal/config"
)

type Find struct {
	root string
}

func FindTool() Find {
	return Find{
		root: config.Config.WorkingDir,
	}
}

func (f Find) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var findArgs struct {
		Re       string `json:"re"`
		Expected string `json:"expected"`
		Path     string `json:"path"`
		Context  *int   `json:"context"`
	}
	if err := json.Unmarshal(args, &findArgs); err != nil {
		return "", err
	}

	reText := strings.TrimSpace(findArgs.Re)
	if reText == "" {
		return "", fmt.Errorf("re must not be empty")
	}
	re, err := regexp.Compile(reText)
	if err != nil {
		return "", err
	}

	searchPath := strings.TrimSpace(findArgs.Path)
	searchPath = strings.TrimPrefix(searchPath, "@")
	start, err := common.SafePath(f.root, searchPath)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(start)
	if err != nil {
		return "", err
	}

	mode := findArgs.Expected
	if mode == "" {
		mode = "lines"
	}
	switch mode {
	case "lines", "context", "paths", "count":
	default:
		return "", fmt.Errorf("expected must be one of lines, context, paths, or count")
	}
	contextLines := 1
	if findArgs.Context != nil {
		contextLines = *findArgs.Context
		if contextLines < 0 {
			contextLines = 0
		}
		if contextLines > 10 {
			contextLines = 10
		}
	}

	var builder strings.Builder
	matches := 0
	const maxMatches = 500

	searchFile := func(abs string) error {
		if matches >= maxMatches {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		file, err := os.Open(abs)
		if err != nil {
			return nil
		}
		defer file.Close()

		checked, err := common.BinaryCheck(file)
		if err != nil {
			file.Close()
			return nil
		}
		file = checked

		rel, err := filepath.Rel(f.root, abs)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)

		if mode == "paths" {
			if re.MatchString(rel) {
				fmt.Fprintln(&builder, rel)
				return nil
			}
		}

		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 1024), 1024*1024)
		lines := make([]string, 0)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			return nil
		}

		matchLines := make([]int, 0)
		for i, line := range lines {
			if re.MatchString(line) {
				matchLines = append(matchLines, i)
				switch mode {
				case "lines":
					fmt.Fprintf(&builder, "%s:%d:%s\n", rel, i+1, line)
					matches++
				case "count":
					matches++
				}
				if matches >= maxMatches {
					break
				}
			}
		}

		switch mode {
		case "paths":
			if len(matchLines) > 0 {
				fmt.Fprintln(&builder, rel)
			}
		case "count":
			if len(matchLines) > 0 {
				fmt.Fprintf(&builder, "%s:%d\n", rel, len(matchLines))
			}
		case "context":
			for _, startLine := range mergedContextRanges(matchLines, len(lines), contextLines) {
				for i := startLine.start; i <= startLine.end && matches < maxMatches; i++ {
					mark := "-"
					if containsLine(matchLines, i) {
						mark = ":"
					}
					fmt.Fprintf(&builder, "%s:%d%s%s\n", rel, i+1, mark, lines[i])
					matches++
				}
			}
		}
		return nil
	}

	if info.IsDir() {
		err = filepath.WalkDir(start, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if entry.IsDir() {
				name := entry.Name()
				if path != start && (name == ".git" || name == ".copilot") {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.Type().IsRegular() {
				return searchFile(path)
			}
			return nil
		})
	} else if info.Mode().IsRegular() {
		err = searchFile(start)
	}
	if err != nil {
		return "", err
	}
	if matches >= maxMatches {
		fmt.Fprintf(&builder, "... output limited: %d matches shown\n", maxMatches)
	}

	result := strings.TrimSuffix(builder.String(), "\n")
	if result == "" {
		return "No matches found.", nil
	}
	return WrapToolResult(f.Name(), result), nil
}

func (f Find) Schema() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "find",
			"description": "Search a workspace directory for a regular expression. Use lines for path:line:text matches, context for surrounding lines, paths for matching file paths, or count for matches per file.",

			"parameters": map[string]any{
				"type": "object",

				"properties": map[string]any{
					"re": map[string]any{
						"type":        "string",
						"description": "Required Go regular expression. It is matched against file contents in lines/context/count modes and against relative file paths in paths mode.",
					},

					"expected": map[string]any{
						"type":        "string",
						"description": "Output mode. Default: lines.",
						"enum": []string{
							"lines", "context", "paths", "count",
						},
					},

					"path": map[string]any{
						"type":        "string",
						"description": "Optional workspace-relative file or directory to search. Defaults to the workspace root.",
					},

					"context": map[string]any{
						"type":        "integer",
						"description": "Lines of context before and after each match in context mode. Default: 1; maximum: 10.",
						"default":     1,
					},
				},
				"required": []string{"re"},
			},
		},
	}
}

func (f Find) Name() string { return "find" }

type contextRange struct {
	start int
	end   int
}

func mergedContextRanges(matchLines []int, lineCount, contextLines int) []contextRange {
	if len(matchLines) == 0 {
		return nil
	}
	if contextLines < 0 {
		contextLines = 0
	}

	ranges := make([]contextRange, 0)
	for _, line := range matchLines {
		start := line - contextLines
		if start < 0 {
			start = 0
		}
		end := line + contextLines
		if end >= lineCount {
			end = lineCount - 1
		}

		if len(ranges) == 0 || start > ranges[len(ranges)-1].end+1 {
			ranges = append(ranges, contextRange{start: start, end: end})
		} else if end > ranges[len(ranges)-1].end {
			ranges[len(ranges)-1].end = end
		}
	}
	return ranges
}

func containsLine(lines []int, target int) bool {
	for _, line := range lines {
		if line == target {
			return true
		}
	}
	return false
}

func StubFindResult(result string, args ...string) string {
	result, ok := TrimWrap("<tool_results:find>", result)
	if !ok {
		return "stub_generation_failed..."
	}

	stub := common.Truncate(result, 25) + "\n\t... stubbed."
	if len(args) == 0 {
		return stub
	}
	var findArgs struct {
		Re       string `json:"re"`
		Path     string `json:"path"`
		Expected string `json:"expected"`
	}
	if err := json.Unmarshal([]byte(args[0]), &findArgs); err != nil {
		return stub
	}

	label := findArgs.Re
	if findArgs.Expected != "" {
		label += " (" + findArgs.Expected + ")"
	}
	if findArgs.Path != "" {
		label += " in " + findArgs.Path
	}
	if label == "" {
		return stub
	}
	return fmt.Sprintf("[find: %s]\n%s", label, stub)
}
