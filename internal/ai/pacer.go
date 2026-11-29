package ai

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrReqTooLarge = errors.New("request exceeds TPM limit")
var minWait = 50 * time.Millisecond

type entry struct {
	at     time.Time
	tokens int
}

type Pacer struct {
	mu        sync.Mutex
	limit     int
	Remaining int
	window    time.Duration
	entries   []*entry
}

func NewPacer(limit int) *Pacer {
	return &Pacer{
		limit:     limit,
		Remaining: limit,
		window:    time.Minute,
	}
}

func (p *Pacer) SetLimit(limit int) {
	if limit < 0 {
		limit = 0
	}
	p.mu.Lock()
	p.limit = limit
	p.mu.Unlock()
}

func (p *Pacer) SetRemaining(remaining int) {
	if remaining < 0 {
		remaining = 0
	}
	p.mu.Lock()
	if remaining > p.limit {
		remaining = p.limit
	}
	p.Remaining = remaining
	p.mu.Unlock()
}

func (p *Pacer) GetRemaining() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Remaining
}

func (p *Pacer) pruneLocked(now time.Time) {
	cut := now.Add(-p.window)
	i := 0
	for {
		if i >= len(p.entries) {
			break
		}
		if p.entries[i].at.After(cut) {
			break
		}
		i++
	}
	p.entries = p.entries[i:]
}

func (p *Pacer) usedLocked() int {
	used := 0
	for _, e := range p.entries {
		used += e.tokens
	}
	return used
}

func (p *Pacer) Used() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked(time.Now())
	return p.usedLocked()
}

func (p *Pacer) Limit() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.limit
}

type Reservation struct {
	p         *Pacer
	e         *entry
	committed bool
}

func (p *Pacer) Aquire(ctx context.Context, tokens int, onWait func(time.Duration)) (*Reservation, error) {
	if tokens < 0 {
		tokens = 0
	}
	for {
		p.mu.Lock()
		now := time.Now()
		p.pruneLocked(now)

		if tokens > p.limit {
			p.mu.Unlock()
			return nil, ErrReqTooLarge
		}

		used := p.usedLocked()
		if used+tokens <= p.limit {
			e := &entry{
				at:     now,
				tokens: tokens,
			}
			p.entries = append(p.entries, e)
			p.mu.Unlock()
			return &Reservation{
				p: p,
				e: e,
			}, nil
		}

		need := used + tokens - p.limit
		freed := 0
		wait := p.window
		for _, e := range p.entries {
			freed += e.tokens
			if freed >= need {
				wait = e.at.Add(p.window).Sub(now)
				break
			}
		}

		p.mu.Unlock()

		if wait < minWait {
			wait = minWait
		}
		if onWait != nil {
			onWait(wait)
		}

		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		}
	}
}

func (p *Pacer) Acquire(ctx context.Context, tokens int, onWait func(time.Duration)) (*Reservation, error) {
	return p.Aquire(ctx, tokens, onWait)
}

func (r *Reservation) Commit(actual int) {
	if r == nil || r.p == nil || r.e == nil {
		return
	}
	if actual < 0 {
		actual = 0
	}
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	if r.committed {
		return
	}
	r.e.tokens = actual
	r.committed = true
}

func (r *Reservation) Cancel() {
	r.Commit(0)
}

func (p *Pacer) Observe(remaining int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.pruneLocked(now)
	if gap := p.limit - remaining - p.usedLocked(); gap > 0 {
		p.entries = append(
			p.entries,
			&entry{
				at:     now,
				tokens: gap,
			},
		)
	}
}
