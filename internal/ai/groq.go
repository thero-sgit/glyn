package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/thero-sgit/glyn/internal/ai/agent"
	"github.com/thero-sgit/glyn/internal/ai/common"
	"github.com/thero-sgit/glyn/internal/config"
)

const summaryModel = "openai/gpt-oss-20b"

type StreamRequest struct {
	Model               string           `json:"model"`
	Messages            []common.Message `json:"messages"`
	ReasoningFormat     string           `json:"reasoning_format,omitempty"`
	ReasoningEffort     string           `json:"reasoning_effort,omitempty"`
	Stream              bool             `json:"stream"`
	Tools               []map[string]any `json:"tools,omitempty"`
	MaxCompletionTokens *int             `json:"max_completion_tokens,omitempty"`
}

type groq struct {
	url    string
	apiKey string

	//
	estimator         *Estimator
	pacer             *Pacer
	summaryPacer      *Pacer
	max_output_length int
}

func newGroq() *groq {
	return &groq{
		url:               "https://api.groq.com/openai/v1",
		apiKey:            config.Config.GroqApiKey,
		estimator:         NewEstimator(),
		pacer:             NewPacer(7000),
		summaryPacer:      NewPacer(8000),
		max_output_length: 2000,
	}
}

func (q *groq) onStreamFinish(promptTokens, totalTokens int) {
	q.pacer.Observe(q.pacer.GetRemaining())
	q.estimator.Observe(promptTokens)
}

func (q *groq) pacerForModel(model string) *Pacer {
	if model == summaryModel && model != config.Config.Model.Name {
		return q.summaryPacer
	}
	return q.pacer
}

func (g *groq) CreateChatCompletionStream(ctx context.Context, reqBody StreamRequest, onWait func(bool)) (*common.ChatCompletionStream, error) {
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return &common.ChatCompletionStream{}, err
	}

	pacer := g.pacerForModel(reqBody.Model)
	for {
		raw := RequestTokens(JsonTokens(reqBody.Tools), reqBody.Messages)
		estimate := g.estimator.Adjust(raw)
		reservedTokens := g.max_output_length
		if reqBody.MaxCompletionTokens != nil && *reqBody.MaxCompletionTokens > 0 {
			reservedTokens = *reqBody.MaxCompletionTokens
		}

		req, err := http.NewRequestWithContext(ctx, "POST", g.url+"/chat/completions", bytes.NewReader(jsonData))
		if err != nil {
			return &common.ChatCompletionStream{}, err
		}

		req.Header.Set("Authorization", "Bearer "+g.apiKey)
		req.Header.Set("Content-Type", "application/json")

		waitingForPacer := false
		reservation, err := pacer.Acquire(ctx, estimate+reservedTokens, func(time.Duration) {
			if onWait != nil && !waitingForPacer {
				onWait(true)
				waitingForPacer = true
			}
		})
		if err != nil {
			return &common.ChatCompletionStream{}, err
		}
		if waitingForPacer && onWait != nil {
			onWait(false)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			reservation.Cancel()
			return &common.ChatCompletionStream{}, err
		}

		if n, err := strconv.Atoi(resp.Header.Get("x-ratelimit-limit-tokens")); err == nil {
			pacer.SetLimit(n)
		}

		if n, err := strconv.Atoi(resp.Header.Get("x-ratelimit-remaining-tokens")); err == nil {
			pacer.SetRemaining(n)
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			reservation.Cancel()
			pacer.Observe(0)
			if onWait != nil {
				onWait(true)
			}
			if err := waitForRateLimitReset(ctx, resp.Header.Get("x-ratelimit-reset-tokens")); err != nil {
				return &common.ChatCompletionStream{}, ErrReqTooLarge
			}
			if onWait != nil {
				onWait(false)
			}
			continue
		}

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			reservation.Cancel()
			return &common.ChatCompletionStream{}, fmt.Errorf("API Error (%d): %s", resp.StatusCode, string(body))
		}

		return &common.ChatCompletionStream{
			Body:   resp.Body,
			Reader: bufio.NewReader(resp.Body),
			OnFinish: func(promptTokens, totalTokens int) {
				reservation.Commit(totalTokens)
				pacer.Observe(pacer.GetRemaining())
				g.estimator.Observe(promptTokens)
			},
		}, nil
	}
}

func waitForRateLimitReset(ctx context.Context, reset string) error {
	delay, err := time.ParseDuration(strings.TrimSpace(reset))
	if err != nil || delay <= 0 {
		delay = time.Second
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func waitStatusCallback(ctx context.Context, eventsChan chan<- common.Event) func(bool) {
	return func(waiting bool) {
		if eventsChan == nil {
			return
		}
		status := "Thinking"
		if waiting {
			status = "Reflecting"
		}
		select {
		case eventsChan <- common.Status{Text: status}:
		case <-ctx.Done():
		}
	}
}

func (g *groq) handlePrompt(ctx context.Context, a *agent.Agent, messages []common.Message, eventsChan chan<- common.Event) (common.ChatCompletionStream, error) {
	raw := RequestTokens(JsonTokens(a.ToolSchemas()), messages)
	estimate := g.estimator.Adjust(raw) + g.max_output_length
	projected := g.pacer.Used() + estimate

	if HowSum(projected, g.pacer.Limit()) != Keep {
		common.PruneAndFit(&messages)
	}

	req := StreamRequest{
		Model:           config.Config.Model.Name,
		Messages:        messages,
		ReasoningEffort: config.Config.Effort.Name,
		ReasoningFormat: "parsed",
		Stream:          true,
		Tools:           a.ToolSchemas(),
	}

	stream, err := g.CreateChatCompletionStream(ctx, req, waitStatusCallback(ctx, eventsChan))
	if err != nil {
		return common.ChatCompletionStream{}, fmt.Errorf("groq completion failed: %w", err)
	}

	return *stream, nil
}

type GroqModelInfo struct {
	Id                          string   `json:"id"`
	Object                      string   `json:"object"`
	Created                     int      `json:"created"`
	OwnedBy                     string   `json:"owned_by"`
	Active                      bool     `json:"active"`
	ContextWindow               int      `json:"context_window"`
	PublicApps                  string   `json:"public_apps,omitempty"`
	MaxCompletionTokens         int      `json:"max_completion_tokens"`
	HuggingFaceId               string   `json:"hugging_face_id"`
	Name                        string   `json:"name"`
	InputModalities             []string `json:"input_modalities"`
	OutputModalities            []string `json:"output_modalities"`
	ContextLength               int      `json:"context_length"`
	MaxOutputLength             int      `json:"max_output_length"`
	SupportedSamplingParameters []string `json:"supported_sampling_parameters"`
	SupportedFeatures           []string `json:"supported_features"`
}

type GroqModelList struct {
	Object string          `json:"object"`
	Data   []GroqModelInfo `json:"data"`
}

func (g groq) getModels(ctx context.Context) (GroqModelList, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", g.url+"/models", nil)
	if err != nil {
		return GroqModelList{}, err
	}

	req.Header.Set("Authorization", "Bearer "+g.apiKey)
	req.Header.Set("Content-Type", "application/json")

	const retryInterval = 3 * time.Second
	for {
		resp, err := http.DefaultClient.Do(req.Clone(ctx))
		if err != nil {
			if ctx.Err() != nil {
				return GroqModelList{}, ctx.Err()
			}
			if err := waitForModelRetry(ctx, retryInterval); err != nil {
				return GroqModelList{}, err
			}
			continue
		}

		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return GroqModelList{}, ctx.Err()
			}
			if err := waitForModelRetry(ctx, retryInterval); err != nil {
				return GroqModelList{}, err
			}
			continue
		}

		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			err := fmt.Errorf("models API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
			if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < http.StatusInternalServerError {
				return GroqModelList{}, err
			}
			if waitErr := waitForModelRetry(ctx, retryInterval); waitErr != nil {
				return GroqModelList{}, waitErr
			}
			continue
		}

		var modelList GroqModelList
		if err := json.Unmarshal(body, &modelList); err != nil {
			return GroqModelList{}, fmt.Errorf("decode models response: %w", err)
		}
		return modelList, nil
	}
}

func waitForModelRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
