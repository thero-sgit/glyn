package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	jailit "jailit"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/thero-sgit/glyn/internal/ai/agent/tools"
	"github.com/thero-sgit/glyn/internal/ai/common"
	co "github.com/thero-sgit/glyn/internal/common"
)

type AgentRunFuncPackage struct {
	StreamFunc     func(ctx context.Context, a *Agent, messages []common.Message, eventsChan chan<- common.Event) (common.ChatCompletionStream, error)
	OnStreamFinish func(p, c int)
}

type Agent struct {
	role            string
	maxTurns        int
	Tools           map[string]tools.Tool
	approveAllShell atomic.Bool
	//
	funcPackage AgentRunFuncPackage
}

func (a *Agent) ApproveAllShellForSession() {
	a.approveAllShell.Store(true)
}

func (a *Agent) ResetSessionApprovals() {
	a.approveAllShell.Store(false)
}

func NewAgent(ctx context.Context, role string, maxTurns int, funcPackage AgentRunFuncPackage, sandbox_policy *jailit.Policy) Agent {
	t := map[string]tools.Tool{
		"read_file":  tools.ReadFileTool(),
		"web_search": tools.WebSearchTool(),
		"tree":       tools.TreeTool(),
		"find":       tools.FindTool(),
	}

	sb, err := jailit.New()
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := sb.Check(ctx); err == nil {
			t["shell"] = tools.NewShellTool(sb, sandbox_policy)
		}
	}

	return Agent{
		role:        role,
		maxTurns:    maxTurns,
		Tools:       t,
		funcPackage: funcPackage,
	}
}

func (a *Agent) Run(
	ctx context.Context,
	history []common.Message,
	messageTs string,
	c chan common.Chunk,
	eventsChan chan<- common.Event,
	wtdc chan<- common.MessageWrapper,
) ([]common.Message, error) {
	history = withSystemPrompt(history)

	for turn := 0; turn < a.maxTurns; turn++ {
		if err := ctx.Err(); err != nil {
			return history, err
		}

		msg, finish, err := a.streamTurn(ctx, history, c, wtdc, messageTs, eventsChan)
		now := time.Now().Format(co.TsFormat)
		if err != nil {
			return history, err
		}

		history = append(history, msg)
		persistMessage(ctx, wtdc, common.MessageWrapper{Msg: msg, Time: now})

		if len(msg.ToolCalls) == 0 && finish == "stop" {
			return history, nil
		}
		if len(msg.ToolCalls) == 0 {
			continue
		}

		results := a.executeTools(ctx, msg.ToolCalls, eventsChan)
		history = append(history, results...)
		for _, result := range results {
			persistMessage(ctx, wtdc, common.MessageWrapper{
				Msg:  result,
				Time: time.Now().Format(co.TsFormat),
			})
		}

		if ctx.Err() != nil {
			return history, ctx.Err()
		}
	}

	return history, errors.New("max turns reached")
}

func (a *Agent) streamTurn(
	ctx context.Context,
	history []common.Message,
	c chan common.Chunk,
	wtdc chan<- common.MessageWrapper,
	messageTs string,
	eventsChan chan<- common.Event,
) (common.Message, string, error) {

	stream, err := a.funcPackage.StreamFunc(ctx, a, history, eventsChan)
	if err != nil {
		return common.Message{}, "", err
	}
	defer stream.Close()
	finishStream := a.funcPackage.OnStreamFinish
	if stream.OnFinish != nil {
		finishStream = stream.OnFinish
	}
	if err := sendChunk(ctx, c, common.Chunk{TurnStart: true}); err != nil {
		return common.Message{}, "", err
	}

	if msg := history[len(history)-1]; msg.Role == "user" {
		persistMessage(ctx, wtdc, common.MessageWrapper{Msg: msg, Time: messageTs})
	}

	var text strings.Builder
	var calls []common.ToolCall
	var finish string
	var lastUsage *common.GroqUsage
	streamFinishReported := false

	for {
		select {
		case <-ctx.Done():
			if !streamFinishReported {
				finishStream(0, 0)
				streamFinishReported = true
			}
			return common.Message{Role: "assistant", Content: text.String(), ToolCalls: calls}, finish, nil
		default:
		}

		chunk, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if !streamFinishReported {
					if lastUsage != nil {
						finishStream(lastUsage.PromptTokens, lastUsage.TotalTokens)
					} else {
						finishStream(0, 0)
					}
					streamFinishReported = true
				}
				break
			}
			if !streamFinishReported {
				finishStream(0, 0)
				streamFinishReported = true
			}
			return common.Message{}, "", err
		}

		if usage := chunk.GetUsage(); usage != nil {
			lastUsage = usage
		}

		if len(chunk.Choices) == 0 {
			continue
		}

		delta := chunk.Choices[0].Delta
		reasoningContent := delta.ReasoningContent
		if reasoningContent == "" {
			reasoningContent = delta.Reasoning
		}

		if reasoningContent != "" {
			if err := sendChunk(ctx, c, common.Chunk{Data: reasoningContent, Reasoning: true}); err != nil {
				return common.Message{}, "", err
			}
		}

		content := delta.Content
		if content != "" {
			if content == "[DONE]" {
				if lastUsage != nil {
					finishStream(lastUsage.PromptTokens, lastUsage.TotalTokens)
				} else {
					finishStream(0, 0)
				}
				streamFinishReported = true
				break
			}

			if err := sendChunk(ctx, c, common.Chunk{Data: content}); err != nil {
				return common.Message{}, "", err
			}
			text.WriteString(content)
		}

		for _, tc := range delta.ToolCalls {
			for len(calls) <= tc.Index {
				calls = append(calls, common.ToolCall{Type: "function"})
			}

			call := &calls[tc.Index]
			if tc.Id != "" {
				call.Id = tc.Id
			}
			if tc.Function.Name != "" {
				call.Function.Name = tc.Function.Name
			}

			call.Function.Arguments = call.Function.Arguments + tc.Function.Arguments
		}

		if chunk.Choices[0].FinishReason != nil && *chunk.Choices[0].FinishReason != "" {
			finish = *chunk.Choices[0].FinishReason
			if finish == "stop" {
				if err := sendChunk(ctx, c, common.Chunk{EOS: true}); err != nil {
					return common.Message{}, "", err
				}
				if !streamFinishReported {
					if lastUsage != nil {
						finishStream(lastUsage.PromptTokens, lastUsage.TotalTokens)
					} else {
						finishStream(0, 0)
					}
					streamFinishReported = true
				}
			}
		}
	}

	return common.Message{Role: "assistant", Content: text.String(), ToolCalls: calls}, finish, nil
}

func persistMessage(ctx context.Context, wtdc chan<- common.MessageWrapper, msg common.MessageWrapper) {
	select {
	case wtdc <- msg:
	case <-ctx.Done():
	}
}

func sendChunk(ctx context.Context, chunks chan<- common.Chunk, chunk common.Chunk) error {
	select {
	case chunks <- chunk:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *Agent) executeTools(ctx context.Context, calls []common.ToolCall, eventsChan chan<- common.Event) []common.Message {
	outputs := make([]common.Message, len(calls))
	var wg sync.WaitGroup

	for i, call := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case eventsChan <- common.ToolStart{ID: call.Id, Name: call.Function.Name, Args: call.Function.Arguments}:
			case <-ctx.Done():
				return
			}

			var result string
			tool, ok := a.Tools[call.Function.Name]

			switch {
			case !ok:
				result = fmt.Sprintf("error: unknown tool %s", call.Function.Name)
			case !json.Valid([]byte(call.Function.Arguments)):
				result = "error: arguments were not valid JSON, please retry"
			default:
				approved := true
				if call.Function.Name == "shell" && !a.approveAllShell.Load() {
					response := make(chan common.ToolApprovalDecision, 1)
					select {
					case eventsChan <- common.ToolApproval{
						ID:       call.Id,
						Name:     call.Function.Name,
						Args:     call.Function.Arguments,
						Response: response,
					}:
					case <-ctx.Done():
						return
					}

					select {
					case decision := <-response:
						approved = decision != common.ToolApprovalDeny
						if decision == common.ToolApprovalApproveAll {
							a.ApproveAllShellForSession()
						}
					case <-ctx.Done():
						return
					}
				}

				if !approved {
					result = tools.WrapToolResult("shell", "error: shell command denied by user")
				} else {
					r, err := tool.Run(ctx, json.RawMessage(call.Function.Arguments))
					if err != nil {
						result = "error: " + err.Error()
					} else {
						result = r
					}
				}
			}

			outputs[i] = common.Message{Role: "tool", ToolCallId: call.Id, Content: result}
			select {
			case eventsChan <- common.ToolDone{
				ID:     call.Id,
				Name:   call.Function.Name,
				Result: result,
			}:
			case <-ctx.Done():
			}
		}()
	}

	wg.Wait()
	return outputs
}

func (a *Agent) ToolSchemas() []map[string]any {
	var schemas []map[string]any
	for _, tool := range a.Tools {
		schemas = append(schemas, tool.Schema())
	}

	return schemas
}
