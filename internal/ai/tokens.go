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
		switch{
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

func JsonTokens(v any) int {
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

func RequestTokens(system string, toolTokens int, msgs []common.Message) int {
	return perMessage + text(system) + toolTokens + messages(msgs)
}


type Estimator struct {
	mu 	  sync.Mutex
	ratio float64
}

func NewEstimator() *Estimator {
	return &Estimator{
		ratio: 1.1,
	}
}

func (e *Estimator) Adjust(raw int) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return int(math.Ceil(float64(raw) * e.ratio))
}

func (e *Estimator) Observe(raw, actual int) {
	if raw <= 0 || actual <= 0 {
		return
	}
	r := float64(actual) / float64(raw)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ratio = 0.7 * e.ratio + 0.3 * r
	e.ratio = math.Min(math.Max(e.ratio, 0.5), 2.0)
}