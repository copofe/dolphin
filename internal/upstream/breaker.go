package upstream

import (
	"sync"
	"time"
)

type Outcome int

const (
	Success Outcome = iota
	Ignore
	ConnectFailure
	ServerFailure
)

type sample struct {
	at     time.Time
	failed bool
}

type circuit struct {
	samples    []sample
	failures   int
	opened     time.Time
	probe      bool
	generation uint64
}

type Breakers struct {
	mu               sync.Mutex
	states           map[string]*circuit
	now              func() time.Time
	Window, Cooldown time.Duration
	Minimum          int
}

func NewBreakers() *Breakers {
	return &Breakers{
		states:   map[string]*circuit{},
		now:      time.Now,
		Window:   time.Minute,
		Cooldown: 15 * time.Second,
		Minimum:  5,
	}
}

// Begin gives a single completion callback to each admitted attempt. Its
// generation keeps late completions from an older circuit from closing a probe.
func (b *Breakers) Begin(id string) (func(Outcome), bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.states[id]
	if c == nil {
		c = &circuit{}
		b.states[id] = c
	}
	if !c.opened.IsZero() {
		if b.now().Sub(c.opened) < b.Cooldown || c.probe {
			return nil, false
		}
		c.probe = true
	}
	generation := c.generation
	var once sync.Once
	return func(out Outcome) { once.Do(func() { b.finish(id, generation, out) }) }, true
}

func (b *Breakers) finish(id string, generation uint64, out Outcome) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.states[id]
	if c == nil || c.generation != generation {
		return
	}
	now := b.now()
	if c.probe {
		c.probe = false
		c.generation++
		if out == Ignore {
			return
		}
		if out == Success {
			c.opened = time.Time{}
			c.samples = nil
			c.failures = 0
		} else {
			c.opened = now
		}
		return
	}
	if out == Ignore {
		return
	}
	cutoff := now.Add(-b.Window)
	i := 0
	for i < len(c.samples) && c.samples[i].at.Before(cutoff) {
		if c.samples[i].failed {
			c.failures--
		}
		i++
	}
	c.samples = append(c.samples[i:], sample{now, out != Success})
	if out != Success {
		c.failures++
	}
	if c.failures >= b.Minimum && 2*c.failures >= len(c.samples) {
		c.opened = now
		c.generation++
	}
}

type BreakerStatus struct {
	State               string `json:"state"` // closed | open | half_open
	Failures            int    `json:"failures"`
	CooldownRemainingMS int64  `json:"cooldown_remaining_ms,omitempty"`
}

func (b *Breakers) Inspect(id string) BreakerStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.states[id]
	if c == nil {
		return BreakerStatus{State: "closed"}
	}
	st := BreakerStatus{State: "closed", Failures: c.failures}
	if !c.opened.IsZero() {
		elapsed := b.now().Sub(c.opened)
		if elapsed < b.Cooldown {
			st.State = "open"
			st.CooldownRemainingMS = (b.Cooldown - elapsed).Milliseconds()
		} else {
			st.State = "half_open"
		}
	}
	return st
}

func (b *Breakers) Reset(id string) {
	b.mu.Lock()
	delete(b.states, id)
	b.mu.Unlock()
}
