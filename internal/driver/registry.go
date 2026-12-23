package driver

import (
	"fmt"
	"sort"
	"sync"
)

type Registry struct {
	mu      sync.RWMutex
	drivers map[string]Driver
}

func NewRegistry() *Registry {
	return &Registry{drivers: map[string]Driver{}}
}

func (r *Registry) Register(d Driver) {
	id := d.Manifest().ID
	r.mu.Lock()
	r.drivers[id] = d
	r.mu.Unlock()
}

// RegisterPlugin registers a plugin driver only if the ID does not collide with a built-in/compat driver
// or a different already-registered plugin instance.
func (r *Registry) RegisterPlugin(d Driver) error {
	id := d.Manifest().ID
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.drivers[id]; ok && existing != d {
		if existing.Manifest().Category != "plugin" {
			return fmt.Errorf("plugin id %q conflicts with built-in driver", id)
		}
		return fmt.Errorf("plugin id %q is already registered by another plugin", id)
	}
	r.drivers[id] = d
	return nil
}

// UnregisterIf removes id only if it still points to target (prevents a conflicting plugin from removing a built-in driver).
func (r *Registry) UnregisterIf(id string, target Driver) {
	r.mu.Lock()
	if cur, ok := r.drivers[id]; ok && cur == target {
		delete(r.drivers, id)
	}
	r.mu.Unlock()
}

func (r *Registry) Get(id string) (Driver, bool) {
	r.mu.RLock()
	d, ok := r.drivers[id]
	r.mu.RUnlock()
	return d, ok
}

func (r *Registry) List() []Driver {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]string, 0, len(r.drivers))
	for id := range r.drivers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Driver, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.drivers[id])
	}
	return out
}

func (r *Registry) KnownIDs() map[string]bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]bool, len(r.drivers))
	for id := range r.drivers {
		out[id] = true
	}
	return out
}
