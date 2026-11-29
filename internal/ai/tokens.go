package ai

import (
	"encoding/json"
	"math"
	"sync"
	"unicode"

	"github.com/thero-sgit/glyn/internal/ai/common"
)

const (
	perMessage  = 4
	perToolCall = 4
	replyPrimer = 3
)

func text(s string) int {
	if s == "" {
		return 0
	}

	var word, pucnt, other int
	for _, r := range s {
		switch {
		case r > 127:
			other++
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '\n':
			word++
		default:
			pucnt++
		}
	}

	n := float64(word)/4.5 + float64(pucnt)/1.5 + float64(other)
	return int(math.Ceil(n))
}

func JsonTokens(v []map[string]any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return text(string(b))
}

func messages(msgs []common.Message) int {
	total := replyPrimer
	for _, m := range msgs {
		total += perMessage + text(m.Content)
		for _, tc := range m.ToolCalls {
			total += perToolCall + text(tc.Function.Name) + text(tc.Function.Arguments)
		}
	}
	return total
}

func RequestTokens(toolTokens int, msgs []common.Message) int {
	return perMessage + toolTokens + messages(msgs)
}

type Estimator struct {
	mu    sync.Mutex
	ratio float64

	//
	currRaw int
}

func NewEstimator() *Estimator {
	return &Estimator{
		ratio: 1.1,
	}
}

func (e *Estimator) Adjust(raw int) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.currRaw = raw
	estimate := float64(raw) * e.ratio
	return int(math.Ceil(estimate - 1e-9))
}

func (e *Estimator) Observe(actual int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.currRaw <= 0 || actual <= 0 {
		return
	}
	r := float64(actual) / float64(e.currRaw)
	e.ratio = 0.7*e.ratio + 0.3*r
	e.ratio = math.Min(math.Max(e.ratio, 0.5), 2.0)
	e.currRaw = 0
}

type SumAggression int

const (
	Keep SumAggression = iota
	Soft
	Hard
)

func HowSum(tokens, limit int) SumAggression {
	if limit <= 0 {
		return Keep
	}

	prc := (float64(tokens) / float64(limit)) * 100

	switch {
	case prc >= 75.0:
		return Hard

	case prc >= 60.0:
		return Soft

	default:
		return Keep
	}
}
