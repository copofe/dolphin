package driver

import (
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

func (r *Registry) Unregister(id string) {
	r.mu.Lock()
	delete(r.drivers, id)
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
