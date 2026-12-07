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
	FirstAudioTimeout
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
	return &Breakers{states: map[string]*circuit{}, now: time.Now, Window: time.Minute, Cooldown: 15 * time.Second, Minimum: 5}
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
	if c.generation != generation {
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

// States uses 0 for closed, 1 for open and 2 for a running half-open probe.
func (b *Breakers) States() map[string]float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]float64, len(b.states))
	for id, c := range b.states {
		var state float64
		if !c.opened.IsZero() {
			state = 1
		}
		if c.probe {
			state = 2
		}
		out[id] = state
	}
	return out
}
