package driver

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
	"dolphin/catalog"
)

type VendorCatalog struct {
	Driver string                 `yaml:"driver" json:"driver"`
	Models []ModelSpec            `yaml:"models" json:"models"`
	Voices map[string][]VoiceSpec `yaml:"voices" json:"voices"`
}

type CatalogStore struct {
	mu          sync.RWMutex
	overrideDir string
	byDriver    map[string]VendorCatalog
}

func NewCatalogStore(overrideDir string) (*CatalogStore, error) {
	c := &CatalogStore{overrideDir: overrideDir}
	if err := c.Reload(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *CatalogStore) Reload() error {
	loaded := make(map[string]VendorCatalog)

	entries, err := fs.ReadDir(catalog.Embedded, ".")
	if err != nil {
		return fmt.Errorf("read embedded catalog: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		raw, err := catalog.Embedded.ReadFile(entry.Name())
		if err != nil {
			return err
		}
		var vc VendorCatalog
		if err := yaml.Unmarshal(raw, &vc); err != nil {
			return fmt.Errorf("parse embedded catalog %s: %w", entry.Name(), err)
		}
		if vc.Driver != "" {
			loaded[vc.Driver] = vc
		}
	}

	if c.overrideDir != "" {
		if dirEntries, err := os.ReadDir(c.overrideDir); err == nil {
			for _, entry := range dirEntries {
				if entry.IsDir() || (!strings.HasSuffix(entry.Name(), ".yaml") && !strings.HasSuffix(entry.Name(), ".yml")) {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(c.overrideDir, entry.Name()))
				if err != nil {
					return fmt.Errorf("read catalog override %s: %w", entry.Name(), err)
				}
				var vc VendorCatalog
				if err := yaml.Unmarshal(raw, &vc); err != nil {
					return fmt.Errorf("parse catalog override %s: %w", entry.Name(), err)
				}
				if vc.Driver != "" {
					loaded[vc.Driver] = vc
				}
			}
		}
	}

	c.mu.Lock()
	c.byDriver = loaded
	c.mu.Unlock()
	return nil
}

func (c *CatalogStore) Models(driverID string) []ModelSpec {
	c.mu.RLock()
	defer c.mu.RUnlock()
	vc, ok := c.byDriver[driverID]
	if !ok {
		return nil
	}
	out := make([]ModelSpec, len(vc.Models))
	copy(out, vc.Models)
	return out
}

func (c *CatalogStore) Model(driverID, modelID string) (ModelSpec, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	vc, ok := c.byDriver[driverID]
	if !ok {
		return ModelSpec{}, false
	}
	for _, m := range vc.Models {
		if m.ID == modelID {
			return m, true
		}
	}
	return ModelSpec{}, false
}

func (c *CatalogStore) Voices(driverID, modelID string) []VoiceSpec {
	c.mu.RLock()
	defer c.mu.RUnlock()
	vc, ok := c.byDriver[driverID]
	if !ok {
		return nil
	}
	list := vc.Voices[modelID]
	if len(list) == 0 {
		// Only prefix-fallback for custom/unknown model variants not explicitly listed in vc.Models.
		knownModel := false
		for _, m := range vc.Models {
			if m.ID == modelID {
				knownModel = true
				break
			}
		}
		if !knownModel {
			keys := make([]string, 0, len(vc.Voices))
			for k := range vc.Voices {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if strings.HasPrefix(modelID, k) || strings.HasPrefix(k, modelID) {
					list = vc.Voices[k]
					break
				}
			}
		}
	}
	out := make([]VoiceSpec, len(list))
	copy(out, list)
	return out
}
