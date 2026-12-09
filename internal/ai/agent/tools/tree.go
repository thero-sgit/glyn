package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/thero-sgit/glyn/internal/common"
	"github.com/thero-sgit/glyn/internal/config"
)

type Tree struct {
	root      string
	max_lines int
}

var noise = map[string]bool{
	"node_modules":  true,
	"vendor":        true,
	"dist":          true,
	"build":         true,
	"bin":           true,
	"target":        true,
	"__pycache__":   true,
	".venv":         true,
	"venv":          true,
	".git":          true,
	".cache":        true,
	"coverage":      true,
	".mypy_cache":   true,
	".pytest_cache": true,
	".ruff_cache":   true,
}

var noiseFiles = map[string]bool{
	".DS_Store": true,
	"Thumbs.db": true,
	".coverage": true,
}

type treeNode struct {
	name  string
	files []string
	dirs  []*treeNode

	fileCount int
	dirCount  int
}

func TreeTool() Tree {
	return Tree{
		root:      config.Config.WorkingDir,
		max_lines: 100,
	}
}

func (t Tree) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var treeArgs treeArgs
	if err := json.Unmarshal(args, &treeArgs); err != nil {
		return "", err
	}

	depth := treeArgs.Depth
	if depth == 0 {
		depth = 2
	}
	if depth < 1 {
		depth = 1
	}
	if depth > 5 {
		depth = 5
	}

	path := strings.TrimSpace(treeArgs.Path)
	path = strings.TrimPrefix(path, "@")
	abs, err := common.SafePath(t.root, path)
	if err != nil {
		return "", err
	}

	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("path %q is not a directory", path)
	}

	state := &treeWalkState{walkedFiles: 0, truncated: false}
	root, err := buildTreeNode(ctx, abs, filepath.Base(abs), state)
	if err != nil {
		return "", err
	}

	var lines []string
	if path != "" {
		appendTreeDirectory(&lines, root, 0, depth, t.max_lines)
	} else {
		appendTreeDirectoryContents(&lines, root, 0, depth, t.max_lines)
	}

	if state.truncated && len(lines) < t.max_lines {
		lines = append(lines, "... output limited: reached 500 walked files")
	}

	for len(lines) > t.max_lines {
		lines = lines[:t.max_lines]
	}

	return WrapToolResult(t.Name(), strings.Join(lines, "\n")), nil
}

func (t Tree) Schema() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "tree",
			"description": "Show the project file structure",

			"parameters": map[string]any{
				"type": "object",

				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Directory reletive to the project root. Default: root.",
					},

					"depth": map[string]any{
						"type":        "integer",
						"description": "Levels to expand, 1-5. Default 2.",
					},
				},
			},
		},
	}
}

func (t Tree) Name() string { return "tree" }

type treeWalkState struct {
	walkedFiles int
	truncated   bool
}

func buildTreeNode(ctx context.Context, path, name string, state *treeWalkState) (*treeNode, error) {
	return buildTreeNodeAtDepth(ctx, path, name, state, 0)
}

func buildTreeNodeAtDepth(ctx context.Context, path, name string, state *treeWalkState, depth int) (*treeNode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	node := &treeNode{name: name}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if noise[entry.Name()] || noiseFiles[entry.Name()] {
			continue
		}

		if entry.IsDir() {
			if depth < 5 {
				child, err := buildTreeNodeAtDepth(ctx, filepath.Join(path, entry.Name()), entry.Name(), state, depth+1)
				if err != nil {
					return nil, err
				}
				node.dirs = append(node.dirs, child)
				node.dirCount++
				node.dirCount += child.dirCount
				node.fileCount += child.fileCount
			} else {
				node.dirCount++
			}
			continue
		}
		if entry.Type().IsRegular() || entry.Type() == 0 {
			if state.walkedFiles >= 500 {
				state.truncated = true
				continue
			}
			node.files = append(node.files, entry.Name())
			node.fileCount++
			state.walkedFiles++
		}
	}

	return node, nil
}

func appendTreeDirectory(lines *[]string, node *treeNode, indent, depth, maxLines int) {
	if len(*lines) >= maxLines {
		return
	}
	*lines = append(*lines, strings.Repeat("    ", indent)+node.name+"/ "+treeSummary(node))
	appendTreeDirectoryContents(lines, node, indent+1, depth, maxLines)
}

func appendTreeDirectoryContents(lines *[]string, node *treeNode, indent, depth, maxLines int) {
	if len(*lines) >= maxLines {
		return
	}

	if indent > depth {
		return
	}

	for _, child := range node.dirs {
		if len(*lines) >= maxLines {
			return
		}
		if indent >= depth {
			*lines = append(*lines, strings.Repeat("    ", indent)+child.name+"/ "+treeSummary(child))
		} else {
			appendTreeDirectory(lines, child, indent, depth, maxLines)
		}
	}

	if len(node.files) > 0 {
		for start := 0; start < len(node.files); start += 40 {
			if len(*lines) >= maxLines {
				return
			}
			end := start + 40
			if end > len(node.files) {
				end = len(node.files)
			}
			fileLine := strings.Repeat("    ", indent) + strings.Join(node.files[start:end], " ")
			if end < len(node.files) {
				fileLine += " ..."
			}
			*lines = append(*lines, fileLine)
		}
	}
}

func treeSummary(node *treeNode) string {
	parts := make([]string, 0, 2)
	if node.fileCount > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", node.fileCount, plural(node.fileCount, "file", "files")))
	} else {
		parts = append(parts, "0 files")
	}
	if node.dirCount > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", node.dirCount, plural(node.dirCount, "directory", "directories")))
	}
	if len(parts) == 0 {
		return "(empty)"
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func plural(count int, singular, pluralForm string) string {
	if count == 1 {
		return singular
	}
	return pluralForm
}

type treeArgs struct {
	Path  string `json:"path"`
	Depth int    `json:"depth"`
}

func StubTreeResult(result string, args ...string) string {
	result, ok := TrimWrap("<tool_results:tree>", result)
	if !ok {
		return "stub_generation_failed..."
	}
	stub := common.Truncate(result, 25) + "\n\t... stubbed."
	if path := stubStringArg(args, "path"); path != "" {
		return fmt.Sprintf("[tree: path=%s]\n%s", path, stub)
	}
	return stub
}
