package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/thero-sgit/glyn/internal/ai/agent"
	"github.com/thero-sgit/glyn/internal/ai/common"
	co "github.com/thero-sgit/glyn/internal/common"
	"github.com/thero-sgit/glyn/internal/config"
	"github.com/thero-sgit/glyn/internal/persistence"
	"github.com/thero-sgit/glyn/internal/sandbox"
)

type Session struct {
	Ctx   context.Context
	cancl context.CancelFunc
	groq  *groq
	Wg    sync.WaitGroup
	agent *agent.Agent

	History []common.Message

	//
	lifecycleMu     sync.Mutex
	sessionStore    *persistence.Store
	msgToDiscChan   chan common.MessageWrapper
	dbWorkerStop    chan struct{}
	dbWorkerDone    chan error
	dbWorkerStarted bool
	activeSessionID string
	closeOnce       sync.Once
	closeErr        error
	errMu           sync.RWMutex
	errChan         chan error
}

func (s *Session) SetNewContext() {
	if s.cancl != nil {
		s.cancl()
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.Ctx = ctx
	s.cancl = cancel
}

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.lifecycleMu.Lock()
		defer s.lifecycleMu.Unlock()

		if s.cancl != nil {
			s.cancl()
		}
		s.Wg.Wait()
		s.closeErr = errors.Join(s.stopDBWorker(), s.sessionStore.Close())
	})
	return s.closeErr
}

func (s *Session) NameSession(message string, errChan chan error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if len(s.History) > 0 || s.activeSessionID != "" {
		return
	}
	s.setErrorChannel(errChan)

	req := StreamRequest{
		Model: summaryModel,
		Messages: []common.Message{
			{Role: "system", Content: "Generate a 3-5 word title for this prompt. Return ONLY the title. MUST BE 3 TO 5 WORDS!"},
			{Role: "user", Content: message},
		},
		Stream: true,
	}

	s.Wg.Add(1)

	var name string
	ctx := s.Ctx
	go func() {
		defer s.Wg.Done()

		requestCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		const idleTimeout = 15 * time.Second
		timer := time.AfterFunc(idleTimeout, cancel)
		defer timer.Stop()

		stream, err := s.groq.CreateChatCompletionStream(requestCtx, req, nil)
		if err != nil {
			s.handleError(err, errChan)
			return
		}
		defer stream.Close()
		finishStream := stream.OnFinish
		if finishStream == nil {
			finishStream = s.groq.onStreamFinish
		}
		var lastUsage *common.GroqUsage
		finishReported := false
		finish := func(promptTokens, totalTokens int) {
			if finishReported {
				return
			}
			finishReported = true
			finishStream(promptTokens, totalTokens)
		}

		for {
			select {
			case <-requestCtx.Done():
				finish(0, 0)
				return
			default:
			}

			response, err := stream.Recv()
			if err != nil {
				if errors.Is(err, io.EOF) {
					if lastUsage != nil {
						finish(lastUsage.PromptTokens, lastUsage.TotalTokens)
					} else {
						finish(0, 0)
					}
					c, err := s.sessionStore.StartNewSession(ctx, name)
					if err != nil {
						s.handleError(err, errChan)
						return
					}
					s.activeSessionID = c.Id
					s.startDBWorker(ctx, c.Id)
					return
				}
				finish(0, 0)
				s.handleError(err, errChan)
				return
			}

			if usage := response.GetUsage(); usage != nil {
				lastUsage = usage
			}
			if len(response.Choices) > 0 {
				chunk := response.Choices[0].Delta.Content
				if chunk != "[DONE]" {
					name += chunk
				}
			}

			timer.Reset(idleTimeout)
		}
	}()
}

func (s *Session) NewPrompt(message string, c chan common.Chunk, errChan chan error, eventsChan chan<- common.Event) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	h := append([]common.Message{}, s.History...)
	h = append(h, common.Message{
		Role:    "user",
		Content: message,
	})

	s.setErrorChannel(errChan)
	now := time.Now().Format(co.TsFormat)

	s.Wg.Add(1)
	ctx := s.Ctx
	go func() {
		defer s.Wg.Done()
		defer close(c)
		defer close(eventsChan)

		requestCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		raw := RequestTokens(JsonTokens(s.agent.ToolSchemas()), h)
		estimate := s.groq.estimator.Adjust(raw) + s.groq.max_output_length
		projected := s.groq.pacer.Used() + estimate
		if HowSum(projected, s.groq.pacer.Limit()) == Hard && len(s.History) > 0 {
			summary, err := s.summarize(requestCtx, s.History, eventsChan)
			if err != nil {
				s.handleError(err, errChan)
				return
			}
			h = append(summary, common.Message{
				Role:    "user",
				Content: message,
			})
		}

		h, err := s.agent.Run(requestCtx, h, now, c, eventsChan, s.msgToDiscChan)
		if err != nil {
			s.handleError(err, errChan)
			return
		}
		s.History = h
	}()
}

const summaryTemplate = `Goal:
Decisions:
Files and paths:
Findings:
Errors and fixes:
Open tasks:
User constraints:`

var summarySections = []string{
	"Goal:",
	"Decisions:",
	"Files and paths:",
	"Findings:",
	"Errors and fixes:",
	"Open tasks:",
	"User constraints:",
}

const summaryModelPrompt = "Merge the previous summary with the newly aged-out conversation turns. " +
	"Drop resolved items and repeated details. Preserve requirements, decisions, constraints, file paths, unresolved tasks, and relevant findings. " +
	"Do not include tool results unless they contain a decision or finding. " +
	"Be brief and keep the entire summary at or below 400 estimated tokens. " +
	"Return exactly this template, with concise text in each section:\n" +
	summaryTemplate

func splitForSummarization(msgs []common.Message, retained int) (string, []common.Message, []common.Message) {
	var previousSummary string
	visible := make([]common.Message, 0, len(msgs))

	for _, msg := range msgs {
		if msg.Role == "system" || msg.Role == "tool" {
			continue
		}

		if msg.Role == "assistant" {
			if summary, ok := extractConversationSummary(msg.Content); ok {
				previousSummary = summary
				continue
			}
		}
		visible = append(visible, msg)
	}

	tailStart := len(visible) - retained
	if tailStart < 0 {
		tailStart = 0
	}

	ageOut := append([]common.Message{}, visible[:tailStart]...)
	tail := append([]common.Message{}, visible[tailStart:]...)
	return previousSummary, ageOut, tail
}

func fitSummarizationMessages(base []common.Message, previousSummary, agedOut string, limit int) []common.Message {
	const summaryOutputLimit = 400
	inputLimit := limit - summaryOutputLimit
	if inputLimit < 1 {
		inputLimit = 1
	}

	build := func(previous, aged string) []common.Message {
		messages := append([]common.Message{}, base...)
		messages = append(messages, common.Message{
			Role: "user",
			Content: "Previous summary:\n" + previous +
				"\n\nNewly aged-out turns:\n" + aged,
		})
		return messages
	}

	candidate := build(previousSummary, agedOut)
	for RequestTokens(0, candidate) > inputLimit && len([]rune(agedOut)) > 0 {
		runes := []rune(agedOut)
		agedOut = string(runes[:len(runes)/2])
		candidate = build(previousSummary, agedOut)
	}
	for RequestTokens(0, candidate) > inputLimit && len([]rune(previousSummary)) > 0 {
		runes := []rune(previousSummary)
		previousSummary = string(runes[:len(runes)/2])
		candidate = build(previousSummary, agedOut)
	}
	if RequestTokens(0, candidate) > inputLimit {
		candidate = build("", "")
	}
	return candidate
}

func extractConversationSummary(content string) (string, bool) {
	const startTag = "<conversation_summary>"
	const endTag = "</conversation_summary>"
	start := strings.Index(content, startTag)
	if start < 0 {
		return "", false
	}
	start += len(startTag)
	end := strings.Index(content[start:], endTag)
	if end < 0 {
		return "", false
	}
	return strings.TrimSpace(content[start : start+end]), true
}

func serializeAgeOut(msgs []common.Message) string {
	var out strings.Builder
	for _, msg := range msgs {
		out.WriteString(msg.Role)
		out.WriteString(": ")
		out.WriteString(strings.TrimSpace(msg.Content))
		out.WriteByte('\n')
		for _, call := range msg.ToolCalls {
			fmt.Fprintf(&out, "tool call: %s(%s)\n", call.Function.Name, call.Function.Arguments)
		}
	}
	return strings.TrimSpace(out.String())
}

func fitSummaryTemplate(content string) string {
	values := make([]string, len(summarySections))
	for i, heading := range summarySections {
		start := strings.Index(content, heading)
		if start < 0 {
			continue
		}
		start += len(heading)
		end := len(content)
		for _, next := range summarySections[i+1:] {
			if pos := strings.Index(content[start:], next); pos >= 0 {
				end = start + pos
				break
			}
		}
		values[i] = strings.TrimSpace(content[start:end])
	}

	for i, value := range values {
		if value == "" {
			values[i] = "- None"
		} else {
			values[i] = "- " + strings.ReplaceAll(strings.TrimSpace(value), "\n", "\n  ")
		}
	}

	var block strings.Builder
	for i, heading := range summarySections {
		fmt.Fprintf(&block, "%s\n%s\n", heading, values[i])
	}

	summary := strings.TrimSpace(block.String())
	for i := len(values) - 1; i >= 0 && text("<conversation_summary>\n"+summary+"\n</conversation_summary>") > 400; i-- {
		for text("<conversation_summary>\n"+summary+"\n</conversation_summary>") > 400 && len([]rune(values[i])) > 2 {
			runes := []rune(values[i])
			values[i] = string(runes[:len(runes)-1])
		}
		block.Reset()
		for j, heading := range summarySections {
			fmt.Fprintf(&block, "%s\n%s\n", heading, values[j])
		}
		summary = strings.TrimSpace(block.String())
	}

	return summary
}

func (s *Session) summarize(ctx context.Context, msgs []common.Message, eventsChan chan<- common.Event) ([]common.Message, error) {
	if len(msgs) == 0 {
		return msgs, nil
	}

	summaryCtx, cancelSummary := context.WithCancel(ctx)
	defer cancelSummary()

	const retainedMessages = 6

	previousSummary, ageOut, tail := splitForSummarization(msgs, retainedMessages)
	summaryMessages := []common.Message{{
		Role:    "system",
		Content: summaryModelPrompt,
	}}
	summaryMessages = fitSummarizationMessages(
		summaryMessages,
		previousSummary,
		serializeAgeOut(ageOut),
		s.groq.pacerForModel(summaryModel).Limit(),
	)

	const summaryOutputLimit = 400
	maxCompletionTokens := summaryOutputLimit

	req := StreamRequest{
		Model:               summaryModel,
		Messages:            summaryMessages,
		ReasoningFormat:     "parsed",
		Stream:              true,
		MaxCompletionTokens: &maxCompletionTokens,
	}

	stream, err := s.groq.CreateChatCompletionStream(summaryCtx, req, waitStatusCallback(summaryCtx, eventsChan))
	if err != nil {
		return nil, fmt.Errorf("summarization completion failed: %w", err)
	}
	defer stream.Close()
	finishStream := stream.OnFinish
	if finishStream == nil {
		finishStream = s.groq.onStreamFinish
	}

	const idleTimeout = 15 * time.Second
	timer := time.AfterFunc(idleTimeout, func() {
		cancelSummary()
	})
	defer timer.Stop()

	var summary strings.Builder
	var lastUsage *common.GroqUsage
	streamFinishReported := false

	for {
		response, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if !streamFinishReported {
					if lastUsage != nil {
						finishStream(lastUsage.PromptTokens, lastUsage.TotalTokens)
					} else {
						finishStream(0, 0)
					}
				}
				break
			}
			if !streamFinishReported {
				finishStream(0, 0)
			}
			return nil, err
		}

		if usage := response.GetUsage(); usage != nil {
			lastUsage = usage
		}
		for _, choice := range response.Choices {
			if choice.Delta.Content != "" && choice.Delta.Content != "[DONE]" {
				summary.WriteString(choice.Delta.Content)
			}
		}
		timer.Reset(idleTimeout)
	}

	summaryText := strings.TrimSpace(summary.String())
	summaryText = fitSummaryTemplate(summaryText)
	summaryBlock := "<conversation_summary>\n" + summaryText + "\n</conversation_summary>"

	result := make([]common.Message, 0, 1+len(tail))
	if len(msgs) > 0 && msgs[0].Role == "system" {
		result = append(result, msgs[0])
	}
	result = append(result, common.Message{
		Role:    "assistant",
		Content: summaryBlock,
	})
	result = append(result, tail...)
	return result, nil
}

func (s *Session) ReadSessions() ([]persistence.ChatSession, error) {
	return s.sessionStore.ListSessions(s.Ctx)
}

func (s *Session) ContinueSession(sessionId string) ([]common.MessageWrapper, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.cancl != nil {
		s.cancl()
	}

	s.Wg.Wait()
	s.SetNewContext()
	s.setErrorChannel(nil)

	oldSessionID := s.activeSessionID
	stopErr := s.stopDBWorker()

	h, err := s.sessionStore.ListMessagesInSession(s.Ctx, sessionId)
	if err != nil {
		if oldSessionID != "" {
			s.startDBWorker(s.Ctx, oldSessionID)
		}
		return nil, errors.Join(err, stopErr)
	}

	s.agent.ResetSessionApprovals()
	go s.unwrapMessages(h)
	s.activeSessionID = sessionId
	s.startDBWorker(s.Ctx, sessionId)
	return h, stopErr
}

func (s *Session) unwrapMessages(messages []common.MessageWrapper) {
	var history []common.Message
	for i := range messages {
		history = append(history, messages[i].Msg)
	}
	s.History = history
}

func (s *Session) writeToDbWorker(notifyCtx context.Context, sessionID string) {
	defer close(s.dbWorkerDone)
	var firstErr error
	appendMessage := func(ctx context.Context, msg common.MessageWrapper) {
		if err := s.sessionStore.AppendMessage(ctx, sessionID, msg); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			s.notifyDBError(notifyCtx, err)
		}
	}

	for {
		select {
		case msg := <-s.msgToDiscChan:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			appendMessage(ctx, msg)
			cancel()
		case <-s.dbWorkerStop:
			for {
				select {
				case msg := <-s.msgToDiscChan:
					drainCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					appendMessage(drainCtx, msg)
					cancel()
				default:
					s.dbWorkerDone <- firstErr
					return
				}
			}
		}
	}
}

func (s *Session) startDBWorker(ctx context.Context, sessionID string) {
	if s.dbWorkerStarted {
		return
	}
	s.dbWorkerStarted = true
	go s.writeToDbWorker(ctx, sessionID)
}

func (s *Session) handleError(err error, errChan chan error) {
	if errChan != nil {
		select {
		case errChan <- err:
			if s.cancl != nil {
				s.cancl()
			}

		default:
		}
	}

	s.SetNewContext()
}

func (s *Session) stopDBWorker() error {
	if !s.dbWorkerStarted {
		return nil
	}

	close(s.dbWorkerStop)
	err := <-s.dbWorkerDone

	s.dbWorkerStarted = false
	s.dbWorkerStop = make(chan struct{})
	s.dbWorkerDone = make(chan error, 1)
	s.msgToDiscChan = make(chan common.MessageWrapper, 2)

	return err
}

func (s *Session) setErrorChannel(errChan chan error) {
	s.errMu.Lock()
	s.errChan = errChan
	s.errMu.Unlock()
}

func (s *Session) notifyDBError(ctx context.Context, err error) {
	s.errMu.RLock()
	errChan := s.errChan
	s.errMu.RUnlock()
	if errChan == nil {
		return
	}

	select {
	case errChan <- err:
	case <-ctx.Done():
	default:
	}
}

func (s *Session) RetrieveModels(c chan []GroqModelInfo, errChan chan error) {
	go func() {
		res, err := s.groq.getModels(context.Background())
		if err != nil {
			s.handleError(err, errChan)
			return
		}

		var models []GroqModelInfo
		for _, model := range res.Data {
			if model.Active && slices.Contains(model.SupportedFeatures, "tools") && slices.Contains(model.SupportedFeatures, "reasoning") {
				models = append(models, model)
			}
		}

		c <- models
	}()
}

func NewSession() *Session {
	msgDC := make(chan common.MessageWrapper, 2)

	s := Session{
		groq:          newGroq(),
		msgToDiscChan: msgDC,
		dbWorkerStop:  make(chan struct{}),
		dbWorkerDone:  make(chan error, 1),
	}

	s.SetNewContext()
	store, err := persistence.Open(s.Ctx)
	if err != nil {
		log.Fatal(err)
	}

	s.sessionStore = store

	sandbox_policy, _, err := sandbox.DefaultPolicy(config.Config.WorkingDir)
	a := agent.NewAgent(s.Ctx, "Main", 25, agent.AgentRunFuncPackage{StreamFunc: s.groq.handlePrompt, OnStreamFinish: s.groq.onStreamFinish}, &sandbox_policy)
	s.agent = &a

	return &s
}
