package common

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/thero-sgit/glyn/internal/ai/agent/tools"
)

type ChatCompletionStream struct {
	Body   io.ReadCloser
	Reader *bufio.Reader
}

type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type tokenUsageSample struct {
	at     time.Time
	tokens int
}

var tokenUsageWindow struct {
	sync.Mutex
	samples []tokenUsageSample
	limit   int
}

func RecordTokenUsage(tokens int) {
	if tokens <= 0 {
		return
	}

	now := time.Now()
	tokenUsageWindow.Lock()
	defer tokenUsageWindow.Unlock()
	tokenUsageWindow.samples = pruneTokenUsage(tokenUsageWindow.samples, now)
	tokenUsageWindow.samples = append(tokenUsageWindow.samples, tokenUsageSample{at: now, tokens: tokens})
}

func SetTokenRateLimit(limit int) {
	if limit <= 0 {
		return
	}

	tokenUsageWindow.Lock()
	tokenUsageWindow.limit = limit
	tokenUsageWindow.Unlock()
}

func TokenUsageLastMinute() (used, limit int) {
	now := time.Now()
	tokenUsageWindow.Lock()
	defer tokenUsageWindow.Unlock()
	tokenUsageWindow.samples = pruneTokenUsage(tokenUsageWindow.samples, now)
	for _, sample := range tokenUsageWindow.samples {
		used += sample.tokens
	}
	return used, tokenUsageWindow.limit
}

func pruneTokenUsage(samples []tokenUsageSample, now time.Time) []tokenUsageSample {
	cutoff := now.Add(-time.Minute)
	recent := samples[:0]
	for _, sample := range samples {
		if sample.at.After(cutoff) {
			recent = append(recent, sample)
		}
	}
	return recent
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
		return GroqStreamChunk{}, nil
	}

	var chunk GroqStreamChunk
	if err := json.Unmarshal([]byte(data), &chunk); err != nil {
		return GroqStreamChunk{}, err
	}
	if chunk.Usage.TotalTokens > 0 {
		RecordTokenUsage(chunk.Usage.TotalTokens)
	} else {
		RecordTokenUsage(chunk.Usage.PromptTokens + chunk.Usage.CompletionTokens)
	}

	return chunk, nil
}

type GroqStreamChunk struct {
	Usage   TokenUsage `json:"usage"`
	Choices []struct {
		Delta struct {
			Content          string     `json:"content"`
			ReasoningContent string     `json:"reasoning_content"`
			Reasoning        string     `json:"reasoning"`
			ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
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

type TurnDone struct{}

func (TurnDone) Pretty() string { return "" }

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

	for i := range *messages {
		message := &(*messages)[i]
		if message.Role == "tool" {
			switch {
			case strings.HasPrefix(message.Content, "<tool_results:web_search>"):
				message.Content = tools.WrapToolResult(
					fmt.Sprintf("web_search:tool_call_id=%s", message.ToolCallId),
					strings.Join(tools.StubWebSearchResults(message.Content), "\n"),
				)
			case strings.HasPrefix(message.Content, "<tool_results:read_file>"):
				message.Content = tools.WrapToolResult(
					fmt.Sprintf("read_file:tool_call_id=%s", message.ToolCallId),
					tools.StubReadFileResult(message.Content),
				)
			}
		}
	}

	return messages
}
