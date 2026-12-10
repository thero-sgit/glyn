package common

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/thero-sgit/glyn/internal/ai/agent/tools"
)

type ChatCompletionStream struct {
	Body     io.ReadCloser
	Reader   *bufio.Reader
	OnFinish func(promptTokens, totalTokens int)
}

func (s *ChatCompletionStream) Close() {
	s.Body.Close()
}

func (s *ChatCompletionStream) Recv() (GroqStreamChunk, error) {
	line, err := s.Reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return GroqStreamChunk{}, err
	}
	if err == io.EOF && line == "" {
		return GroqStreamChunk{}, io.EOF
	}

	line = strings.TrimSpace(line)

	if !strings.HasPrefix(line, "data: ") {
		return GroqStreamChunk{}, nil
	}

	data := strings.TrimPrefix(line, "data: ")

	if data == "[DONE]" {
		var chunk GroqStreamChunk
		if err := json.Unmarshal([]byte(`{"choices":[{"delta":{"content":"[DONE]"}}]}`), &chunk); err != nil {
			return GroqStreamChunk{}, err
		}
		return chunk, nil
	}

	var chunk GroqStreamChunk
	if err := json.Unmarshal([]byte(data), &chunk); err != nil {
		return GroqStreamChunk{}, err
	}
	return chunk, nil
}

type GroqUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type GroqStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content          string     `json:"content"`
			ReasoningContent string     `json:"reasoning_content"`
			Reasoning        string     `json:"reasoning"`
			ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *GroqUsage `json:"usage,omitempty"`
	XGroq *struct {
		Usage *GroqUsage `json:"usage,omitempty"`
	} `json:"x_groq,omitempty"`
}

func (c GroqStreamChunk) GetUsage() *GroqUsage {
	if c.Usage != nil {
		return c.Usage
	}
	if c.XGroq != nil {
		return c.XGroq.Usage
	}

	return nil
}

type ToolCall struct {
	Id    string `json:"id"`
	Index int    `json:"index"`
	Type  string `json:"type"`

	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallId string     `json:"tool_call_id,omitempty"`
}

type MessageWrapper struct {
	ID   string
	Msg  Message
	Time string
}

// UI Events
type Event interface {
	Pretty() string
}

type ToolStart struct{ ID, Name, Args string }

func (t ToolStart) Pretty() string {
	return fmt.Sprintf("%s %s", t.Name, t.Args)
}

type ToolDone struct{ ID, Name, Result string }

func (t ToolDone) Pretty() string {
	return fmt.Sprintf("%s", t.Name)
}

type ToolApprovalDecision uint8

const (
	ToolApprovalDeny ToolApprovalDecision = iota
	ToolApprovalApprove
	ToolApprovalApproveAll
)

type ToolApproval struct {
	ID       string
	Name     string
	Args     string
	Response chan ToolApprovalDecision
}

func (t ToolApproval) Pretty() string {
	return fmt.Sprintf("%s %s", t.Name, t.Args)
}

type TurnDone struct{}

func (TurnDone) Pretty() string { return "" }

type Status struct{ Text string }

func (s Status) Pretty() string { return s.Text }

type Chunk struct {
	Data      string
	EOS       bool
	Reasoning bool
	TurnStart bool
}

func PruneAndFit(messages *[]Message) *[]Message {
	if messages == nil {
		return nil
	}

	latestToolCalls := make(map[string]struct{})
	toolCallsByID := make(map[string]ToolCall)
	for i := len(*messages) - 1; i >= 0; i-- {
		message := &(*messages)[i]
		if message.Role != "assistant" || len(message.ToolCalls) == 0 {
			continue
		}
		for _, call := range message.ToolCalls {
			latestToolCalls[call.Id] = struct{}{}
		}
		break
	}
	for i := range *messages {
		message := &(*messages)[i]
		if message.Role != "assistant" {
			continue
		}
		for _, call := range message.ToolCalls {
			toolCallsByID[call.Id] = call
		}
	}

	for i := range *messages {
		message := &(*messages)[i]
		if message.Role != "tool" {
			continue
		}
		if _, isLatest := latestToolCalls[message.ToolCallId]; isLatest {
			continue
		}
		call, hasCall := toolCallsByID[message.ToolCallId]
		args := ""
		if hasCall {
			args = call.Function.Arguments
		}

		switch {
		case strings.HasPrefix(message.Content, "<tool_results:web_search>"):
			message.Content = tools.WrapToolResult(
				fmt.Sprintf("web_search:tool_call_id=%s", message.ToolCallId),
				strings.Join(tools.StubWebSearchResults(message.Content, args), "\n"),
			)
		case strings.HasPrefix(message.Content, "<tool_results:read_file>"):
			message.Content = tools.WrapToolResult(
				fmt.Sprintf("read_file:tool_call_id=%s", message.ToolCallId),
				tools.StubReadFileResult(message.Content, args),
			)
		case strings.HasPrefix(message.Content, "<tool_results:tree>"):
			message.Content = tools.WrapToolResult(
				fmt.Sprintf("tree:tool_call_id=%s", message.ToolCallId),
				tools.StubTreeResult(message.Content, args),
			)
		case strings.HasPrefix(message.Content, "<tool_results:find>"):
			message.Content = tools.WrapToolResult(
				fmt.Sprintf("find:tool_call_id=%s", message.ToolCallId),
				tools.StubFindResult(message.Content, args),
			)
		}
	}

	return messages
}
