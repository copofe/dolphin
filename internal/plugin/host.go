package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"
	"dolphin/internal/config"
	"dolphin/internal/driver"
)

const maxConsecutiveRestarts = 8

// PluginYAML describes a local subprocess plugin discovered inside <plugins.dir>/<subdir>/plugin.yaml.
type PluginYAML struct {
	ID         string            `yaml:"id"`
	Name       string            `yaml:"name"`
	Command    []string          `yaml:"command"`
	Env        map[string]string `yaml:"env,omitempty"`
	TimeoutSec int               `yaml:"timeout_sec,omitempty"`
}

type managedPlugin struct {
	info     Info
	dir      string
	spec     PluginYAML
	remote   *config.RemotePluginConfig
	client   *Client
	driverID string

	mu     sync.Mutex
	cmd    *exec.Cmd
	socket string
	stopCh chan struct{}
	doneCh chan struct{}
}

// Host supervises local subprocess plugins and remote HTTP/WS plugins,
// dynamically registering/unregistering them in driver.Registry.
type Host struct {
	dir        string
	reg        *driver.Registry
	initialRem []config.RemotePluginConfig

	opMu        sync.Mutex // serializes LoadAll / Reload / AddRemote / ApplySavedStates / UpdatePlugin / RemoveRemote / Close
	mu          sync.Mutex
	plugins     map[string]*managedPlugin
	savedStates map[string]SavedState
	loaded      bool
	closed      bool

	eventCh            chan hookDispatch
	eventStopCh        chan struct{}
	eventWorkerStarted bool
	eventWG            sync.WaitGroup
	droppedEvents      atomic.Int64
}

func NewHost(dir string, remote []config.RemotePluginConfig, reg *driver.Registry) *Host {
	cp := append([]config.RemotePluginConfig(nil), remote...)
	return &Host{
		dir:         strings.TrimSpace(dir),
		reg:         reg,
		initialRem:  cp,
		plugins:     map[string]*managedPlugin{},
		savedStates: map[string]SavedState{},
		eventCh:     make(chan hookDispatch, 1024),
		eventStopCh: make(chan struct{}),
	}
}

// LoadAll discovers local plugins in dir and connects initial remote plugins (idempotent after first run).
// Non-fatal plugin failures are recorded in List() so one broken plugin never stops gateway startup.
func (h *Host) LoadAll(ctx context.Context) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	if h.closed || h.loaded {
		h.mu.Unlock()
		return nil
	}
	h.loaded = true
	h.mu.Unlock()

	if h.dir != "" {
		_ = h.scanDir(ctx)
	}
	for _, rc := range h.initialRem {
		timeoutMS := rc.TimeoutSec * 1000
		if timeoutMS <= 0 {
			timeoutMS = 30000
		}
		state := SavedState{
			ID:         strings.TrimSpace(rc.ID),
			Source:     "config",
			Transport:  "remote",
			Enabled:    true,
			Priority:   100,
			Endpoint:   strings.TrimSpace(rc.URL),
			Token:      rc.Token,
			TimeoutMS:  timeoutMS,
			FailPolicy: "open",
			Options:    map[string]any{},
		}
		if state.ID != "" {
			h.mu.Lock()
			if saved, ok := h.savedStates[state.ID]; ok {
				state.Enabled = saved.Enabled
				if saved.Priority >= 0 {
					state.Priority = saved.Priority
				}
				if saved.TimeoutMS > 0 {
					state.TimeoutMS = saved.TimeoutMS
				}
				if saved.FailPolicy != "" {
					state.FailPolicy = saved.FailPolicy
				}
				if saved.Options != nil {
					state.Options = cloneOptions(saved.Options)
				}
			}
			h.mu.Unlock()
		}
		_ = h.restoreRemoteInner(ctx, state)
	}
	return nil
}

func (h *Host) List() []Info {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Info, 0, len(h.plugins))
	for _, p := range h.plugins {
		p.mu.Lock()
		out = append(out, clonePluginInfo(p.info))
		p.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// applyLiveManifestLocked updates p's manifest, driver registration, and running/error status.
// Caller must hold p.mu.
func (h *Host) applyLiveManifestLocked(p *managedPlugin, m driver.Manifest) {
	oldDriverID := p.driverID
	if hasRole(m.Roles, "driver") {
		if existing, ok := h.reg.Get(m.ID); ok && existing != p.client {
			p.info.Status = "error"
			if existing.Manifest().Category != "plugin" {
				p.info.Error = fmt.Sprintf("plugin id %q conflicts with built-in driver", m.ID)
			} else {
				p.info.Error = fmt.Sprintf("plugin id %q is already registered by another plugin", m.ID)
			}
			if oldDriverID == m.ID {
				p.driverID = ""
			}
			return
		}
		p.client.SetManifest(m)
		if rerr := h.reg.RegisterPlugin(p.client); rerr != nil {
			p.info.Status = "error"
			p.info.Error = rerr.Error()
			if oldDriverID == m.ID {
				p.driverID = ""
			}
			return
		}
		if oldDriverID != "" && oldDriverID != m.ID {
			h.reg.UnregisterIf(oldDriverID, p.client)
		}
		applyManifestToInfo(&p.info, m)
		p.info.Status = "running"
		p.info.Error = ""
		p.driverID = m.ID
		return
	}
	if oldDriverID != "" {
		h.reg.UnregisterIf(oldDriverID, p.client)
	}
	p.client.SetManifest(m)
	applyManifestToInfo(&p.info, m)
	p.info.Status = "running"
	p.info.Error = ""
	p.driverID = ""
}

// Reload rescans local plugins dir (starting new enabled ones, stopping removed ones) and re-checks enabled remote plugins.
func (h *Host) Reload(ctx context.Context) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return errors.New("plugin host is closed")
	}
	h.mu.Unlock()
	if h.dir != "" {
		if err := h.scanDir(ctx); err != nil {
			return err
		}
	}
	h.mu.Lock()
	remotes := make([]*managedPlugin, 0)
	for _, p := range h.plugins {
		p.mu.Lock()
		isEnabledRemote := p.remote != nil && p.info.Enabled
		p.mu.Unlock()
		if isEnabledRemote {
			remotes = append(remotes, p)
		}
	}
	h.mu.Unlock()

	for _, p := range remotes {
		m, err := p.client.ProbeManifest(ctx, p.remote.ID, p.remote.ID)
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return errors.New("plugin host is closed")
		}
		stillPresent := false
		for _, cur := range h.plugins {
			if cur == p {
				stillPresent = true
				break
			}
		}
		if !stillPresent {
			h.mu.Unlock()
			continue
		}
		p.mu.Lock()
		if !p.info.Enabled {
			p.mu.Unlock()
			h.mu.Unlock()
			continue
		}
		if err != nil {
			p.info.Status = "error"
			p.info.Error = err.Error()
		} else if p.remote.ID != "" && m.ID != p.remote.ID {
			p.info.Status = "error"
			p.info.Error = fmt.Sprintf("remote plugin manifest id %q does not match configured id %q", m.ID, p.remote.ID)
		} else {
			h.applyLiveManifestLocked(p, m)
		}
		p.mu.Unlock()
		h.mu.Unlock()
	}
	return nil
}

// ApplySavedStates restores persisted UI remote plugins and applies persisted enabled/options overrides
// to local dir and gateway.yaml config plugins.
func (h *Host) ApplySavedStates(ctx context.Context, saved []SavedState) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return errors.New("plugin host is closed")
	}
	for _, s := range saved {
		if strings.TrimSpace(s.ID) == "" {
			continue
		}
		cp := s
		cp.Options = cloneOptions(s.Options)
		h.savedStates[s.ID] = cp
	}
	h.mu.Unlock()

	for _, s := range saved {
		if strings.TrimSpace(s.ID) == "" {
			continue
		}
		if s.Source == "ui" {
			_ = h.restoreRemoteInner(ctx, s)
			continue
		}
		// Apply saved state to already-loaded dir / config plugins (if LoadAll already ran).
		enabled := s.Enabled
		priority := s.Priority
		timeoutMS := s.TimeoutMS
		failPolicy := s.FailPolicy
		upd := Update{
			Enabled: &enabled,
			Options: cloneOptions(s.Options),
		}
		if priority >= 0 {
			upd.Priority = &priority
		}
		if timeoutMS > 0 {
			upd.TimeoutMS = &timeoutMS
		}
		if failPolicy != "" {
			upd.FailPolicy = &failPolicy
		}
		_, _ = h.updatePluginInner(ctx, s.ID, upd)
	}
	return nil
}

func (h *Host) UpdatePlugin(ctx context.Context, id string, upd Update) (Info, error) {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	return h.updatePluginInner(ctx, id, upd)
}

func (h *Host) updatePluginInner(ctx context.Context, id string, upd Update) (Info, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return Info{}, errors.New("plugin host is closed")
	}
	targetKey, mp := h.findPluginLocked(id)
	if mp == nil {
		h.mu.Unlock()
		return Info{}, errors.New("plugin not found: " + id)
	}

	mp.mu.Lock()
	wasEnabled := mp.info.Enabled
	newEnabled := wasEnabled
	if upd.Enabled != nil {
		newEnabled = *upd.Enabled
	}
	if upd.Priority != nil && *upd.Priority >= 0 {
		mp.info.Priority = *upd.Priority
	}
	if upd.TimeoutMS != nil && *upd.TimeoutMS > 0 {
		mp.info.TimeoutMS = *upd.TimeoutMS
		if mp.client != nil {
			mp.client.SetTimeout(time.Duration(*upd.TimeoutMS) * time.Millisecond)
		}
		if mp.remote != nil {
			mp.remote.TimeoutSec = max(1, (*upd.TimeoutMS+999)/1000)
		}
	}
	if upd.FailPolicy != nil && (*upd.FailPolicy == "open" || *upd.FailPolicy == "closed") {
		mp.info.FailPolicy = *upd.FailPolicy
	}
	if upd.Options != nil {
		mp.info.Options = cloneOptions(upd.Options)
		if mp.client != nil {
			mp.client.SetOptions(mp.info.Options)
		}
	}
	state := SavedState{
		ID:         mp.info.ID,
		Source:     mp.info.Source,
		Transport:  mp.info.Transport,
		Enabled:    newEnabled,
		Priority:   mp.info.Priority,
		Endpoint:   mp.info.Endpoint,
		TimeoutMS:  mp.info.TimeoutMS,
		FailPolicy: mp.info.FailPolicy,
		Options:    cloneOptions(mp.info.Options),
	}
	if mp.remote != nil {
		state.Token = mp.remote.Token
	}
	transport := mp.info.Transport
	dir := mp.dir
	spec := mp.spec
	cli := mp.client
	rem := mp.remote
	mp.mu.Unlock()

	h.savedStates[state.ID] = state
	if targetKey != state.ID {
		h.savedStates[targetKey] = state
	}

	// Disabling an active plugin
	if wasEnabled && !newEnabled {
		if transport == "process" {
			h.mu.Unlock()
			h.stopPlugin(mp)
			mp.mu.Lock()
			mp.driverID = ""
			mp.cmd = nil
			mp.info.Enabled = false
			mp.info.Status = "disabled"
			mp.info.Error = ""
			out := clonePluginInfo(mp.info)
			mp.mu.Unlock()
			return out, nil
		}
		// Remote plugin disable
		mp.mu.Lock()
		driverID := mp.driverID
		mp.driverID = ""
		mp.info.Enabled = false
		mp.info.Status = "disabled"
		mp.info.Error = ""
		out := clonePluginInfo(mp.info)
		mp.mu.Unlock()
		if driverID != "" && cli != nil {
			h.reg.UnregisterIf(driverID, cli)
		}
		if cli != nil {
			cli.CloseIdleConnections()
		}
		h.mu.Unlock()
		return out, nil
	}

	// Re-enabling a disabled plugin
	if !wasEnabled && newEnabled {
		if transport == "process" {
			h.mu.Unlock()
			_ = h.startProcessPlugin(ctx, dir, spec)
			h.mu.Lock()
			_, cur := h.findPluginLocked(state.ID)
			if cur == nil {
				h.mu.Unlock()
				return Info{}, errors.New("failed to start plugin: " + state.ID)
			}
			cur.mu.Lock()
			out := clonePluginInfo(cur.info)
			cur.mu.Unlock()
			h.mu.Unlock()
			return out, nil
		}
		// Remote plugin enable
		mp.mu.Lock()
		mp.info.Enabled = true
		mp.mu.Unlock()
		h.mu.Unlock()

		var expectedID string
		if rem != nil {
			expectedID = rem.ID
		}
		fetchCtx, cancel := context.WithTimeout(ctx, minDuration(time.Duration(state.TimeoutMS)*time.Millisecond, 10*time.Second))
		manifest, err := cli.ProbeManifest(fetchCtx, expectedID, state.ID)
		cancel()

		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return Info{}, errors.New("plugin host is closed")
		}
		mp.mu.Lock()
		if err != nil {
			mp.info.Status = "error"
			mp.info.Error = err.Error()
		} else if expectedID != "" && manifest.ID != expectedID {
			mp.info.Status = "error"
			mp.info.Error = fmt.Sprintf("remote plugin manifest id %q does not match configured id %q", manifest.ID, expectedID)
		} else {
			h.applyLiveManifestLocked(mp, manifest)
		}
		out := clonePluginInfo(mp.info)
		mp.mu.Unlock()
		h.mu.Unlock()
		return out, nil
	}

	// No enabled transition; return updated snapshot
	mp.mu.Lock()
	out := clonePluginInfo(mp.info)
	mp.mu.Unlock()
	h.mu.Unlock()
	return out, nil
}

func (h *Host) restoreRemoteInner(ctx context.Context, state SavedState) error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return errors.New("plugin host is closed")
	}
	h.mu.Unlock()

	cfg := config.RemotePluginConfig{
		ID:         strings.TrimSpace(state.ID),
		URL:        strings.TrimSpace(state.Endpoint),
		Token:      state.Token,
		TimeoutSec: max(1, (state.TimeoutMS+999)/1000),
	}
	if cfg.URL == "" {
		return errors.New("remote plugin url is required")
	}
	timeoutMS := state.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = 30000
	}
	priority := state.Priority
	if priority < 0 {
		priority = 100
	}
	failPolicy := firstNonEmpty(state.FailPolicy, "open")
	source := firstNonEmpty(state.Source, "ui")
	opts := cloneOptions(state.Options)

	timeout := time.Duration(timeoutMS) * time.Millisecond
	cli := newRemoteClient(cfg.URL, cfg.Token, timeout)
	cli.SetOptions(opts)

	id := cfg.ID
	info := Info{
		ID:              id,
		Name:            id,
		ProtocolVersion: "1",
		Roles:           []string{"driver"},
		Transport:       "remote",
		Source:          source,
		Enabled:         state.Enabled,
		Status:          "disabled",
		Endpoint:        cfg.URL,
		Priority:        priority,
		TimeoutMS:       timeoutMS,
		FailPolicy:      failPolicy,
		Options:         opts,
	}

	var liveManifest *driver.Manifest
	if state.Enabled {
		fetchCtx, cancel := context.WithTimeout(ctx, minDuration(timeout, 10*time.Second))
		manifest, err := cli.ProbeManifest(fetchCtx, cfg.ID, cfg.ID)
		cancel()
		if err != nil {
			if id == "" {
				cli.CloseIdleConnections()
				return err
			}
			info.Status = "error"
			info.Error = err.Error()
		} else if cfg.ID != "" && manifest.ID != "" && manifest.ID != cfg.ID {
			info.Status = "error"
			info.Error = fmt.Sprintf("remote plugin manifest id %q does not match configured id %q", manifest.ID, cfg.ID)
		} else {
			if manifest.ID != "" {
				id = manifest.ID
			}
			liveManifest = &manifest
		}
	}
	if id == "" {
		cli.CloseIdleConnections()
		return errors.New("failed to resolve plugin id")
	}
	info.ID = id
	if info.Name == "" {
		info.Name = id
	}

	mp := &managedPlugin{
		info:   info,
		remote: &cfg,
		client: cli,
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		cli.CloseIdleConnections()
		return errors.New("plugin host is closed")
	}
	if old, ok := h.plugins[id]; ok {
		old.mu.Lock()
		oldSource := old.info.Source
		old.mu.Unlock()
		if source == "ui" && (oldSource == "dir" || oldSource == "config") {
			h.mu.Unlock()
			cli.CloseIdleConnections()
			return nil
		}
		h.stopPluginLocked(old)
	}
	if liveManifest != nil {
		mp.mu.Lock()
		h.applyLiveManifestLocked(mp, *liveManifest)
		mp.mu.Unlock()
	}
	h.plugins[id] = mp
	h.mu.Unlock()
	return nil
}

func (h *Host) AddRemote(ctx context.Context, cfg config.RemotePluginConfig) (string, error) {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return "", errors.New("plugin host is closed")
	}
	h.mu.Unlock()
	cfg.ID = strings.TrimSpace(cfg.ID)
	cfg.URL = strings.TrimSpace(cfg.URL)
	if cfg.URL == "" {
		return "", errors.New("remote plugin url is required")
	}
	timeoutMS := cfg.TimeoutSec * 1000
	if timeoutMS <= 0 {
		timeoutMS = 30000
	}
	timeout := time.Duration(timeoutMS) * time.Millisecond
	cli := newRemoteClient(cfg.URL, cfg.Token, timeout)
	fetchCtx, cancel := context.WithTimeout(ctx, minDuration(timeout, 10*time.Second))
	defer cancel()
	manifest, err := cli.ProbeManifest(fetchCtx, cfg.ID, cfg.ID)
	if err != nil {
		cli.CloseIdleConnections()
		return "", err
	}
	if cfg.ID != "" && manifest.ID != "" && manifest.ID != cfg.ID {
		cli.CloseIdleConnections()
		return "", fmt.Errorf("remote plugin manifest id %q does not match configured id %q", manifest.ID, cfg.ID)
	}
	id := firstNonEmpty(manifest.ID, cfg.ID)
	if id == "" {
		cli.CloseIdleConnections()
		return "", errors.New("failed to resolve plugin id")
	}
	cli.SetManifest(manifest)

	timeoutMS = cfg.TimeoutSec * 1000
	if timeoutMS <= 0 {
		if !hasRole(manifest.Roles, "driver") && hasRole(manifest.Roles, "middleware") {
			timeoutMS = 500
		} else {
			timeoutMS = 30000
		}
	}
	cli.SetTimeout(time.Duration(timeoutMS) * time.Millisecond)

	info := Info{
		Transport:  "remote",
		Source:     "ui",
		Enabled:    true,
		Status:     "running",
		Endpoint:   cfg.URL,
		Priority:   100,
		TimeoutMS:  timeoutMS,
		FailPolicy: "open",
		Options:    map[string]any{},
	}
	applyManifestToInfo(&info, manifest)
	info.ID = id

	isDriver := hasRole(manifest.Roles, "driver")
	driverID := ""
	if isDriver {
		driverID = id
	}
	mp := &managedPlugin{
		info:     info,
		remote:   &cfg,
		client:   cli,
		driverID: driverID,
	}

	normURL := strings.TrimRight(cfg.URL, "/")
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		cli.CloseIdleConnections()
		return "", errors.New("plugin host is closed")
	}
	if old, ok := h.plugins[id]; ok {
		old.mu.Lock()
		sameSource := old.info.Transport == "remote" && old.info.Source != "config" && old.remote != nil && strings.TrimRight(old.remote.URL, "/") == normURL
		oldTransport, oldEP, oldSrc := old.info.Transport, old.info.Endpoint, old.info.Source
		old.mu.Unlock()
		if !sameSource {
			h.mu.Unlock()
			cli.CloseIdleConnections()
			return "", fmt.Errorf("plugin id %q is already registered by %s/%s (%s)", id, oldTransport, oldSrc, oldEP)
		}
		h.stopPluginLocked(old)
	}
	if isDriver {
		if rerr := h.reg.RegisterPlugin(cli); rerr != nil {
			h.mu.Unlock()
			cli.CloseIdleConnections()
			return "", rerr
		}
	}
	h.plugins[id] = mp
	h.savedStates[id] = SavedState{
		ID:         id,
		Source:     "ui",
		Transport:  "remote",
		Enabled:    true,
		Priority:   100,
		Endpoint:   cfg.URL,
		Token:      cfg.Token,
		TimeoutMS:  timeoutMS,
		FailPolicy: "open",
		Options:    map[string]any{},
	}
	h.mu.Unlock()
	return id, nil
}

func (h *Host) RemoveRemote(_ context.Context, id string) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	targetKey, p := h.findPluginLocked(id)
	if p == nil {
		h.mu.Unlock()
		return errors.New("plugin not found: " + id)
	}
	p.mu.Lock()
	transport, source := p.info.Transport, p.info.Source
	p.mu.Unlock()
	if transport != "remote" {
		h.mu.Unlock()
		return errors.New("plugin is not a remote plugin: " + id)
	}
	if source == "config" {
		h.mu.Unlock()
		return errors.New("该远程插件由 gateway.yaml 配置，请修改配置文件后重启（可在控制台先停用）")
	}
	h.stopPluginLocked(p)
	delete(h.plugins, targetKey)
	delete(h.savedStates, id)
	delete(h.savedStates, targetKey)
	h.mu.Unlock()
	return nil
}

func (h *Host) Close() {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	wasClosed := h.closed
	h.closed = true
	workerStarted := h.eventWorkerStarted
	list := make([]*managedPlugin, 0, len(h.plugins))
	for _, p := range h.plugins {
		list = append(list, p)
	}
	h.plugins = map[string]*managedPlugin{}
	h.mu.Unlock()

	if !wasClosed {
		close(h.eventStopCh)
	}
	if workerStarted {
		h.eventWG.Wait()
	}

	for _, p := range list {
		h.stopPlugin(p)
	}
}

func (h *Host) findPluginLocked(id string) (string, *managedPlugin) {
	if mp, ok := h.plugins[id]; ok {
		return id, mp
	}
	for k, mp := range h.plugins {
		mp.mu.Lock()
		matches := mp.info.ID == id || mp.driverID == id
		mp.mu.Unlock()
		if matches {
			return k, mp
		}
	}
	return "", nil
}

func (h *Host) scanDir(ctx context.Context) error {
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	discovered := map[string]struct{}{}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		sub := filepath.Join(h.dir, ent.Name())
		yamlPath := filepath.Join(sub, "plugin.yaml")
		raw, err := os.ReadFile(yamlPath)
		if err != nil {
			continue
		}
		var spec PluginYAML
		if err := yaml.Unmarshal(raw, &spec); err != nil {
			slog.Warn("invalid plugin.yaml", "path", yamlPath, "error", err)
			continue
		}
		if spec.ID == "" {
			spec.ID = ent.Name()
		}
		if len(spec.Command) == 0 {
			slog.Warn("plugin.yaml missing command", "path", yamlPath)
			continue
		}
		discovered[spec.ID] = struct{}{}

		h.mu.Lock()
		existing, ok := h.plugins[spec.ID]
		saved, hasSaved := h.savedStates[spec.ID]
		h.mu.Unlock()

		// Honor persisted disabled state for local dir plugins
		if hasSaved && !saved.Enabled {
			if ok {
				existing.mu.Lock()
				isRemote := existing.info.Transport == "remote"
				wasDisabled := existing.info.Status == "disabled" && !existing.info.Enabled
				existing.mu.Unlock()
				if isRemote || wasDisabled {
					continue
				}
				h.stopPlugin(existing)
			}
			timeoutMS := saved.TimeoutMS
			if timeoutMS <= 0 {
				timeoutMS = spec.TimeoutSec * 1000
				if timeoutMS <= 0 {
					timeoutMS = 30000
				}
			}
			priority := saved.Priority
			if priority < 0 {
				priority = 100
			}
			mp := &managedPlugin{
				info: Info{
					ID:              spec.ID,
					Name:            firstNonEmpty(spec.Name, spec.ID),
					ProtocolVersion: "1",
					Roles:           []string{"driver"},
					Transport:       "process",
					Source:          "dir",
					Enabled:         false,
					Status:          "disabled",
					Priority:        priority,
					TimeoutMS:       timeoutMS,
					FailPolicy:      firstNonEmpty(saved.FailPolicy, "open"),
					Options:         cloneOptions(saved.Options),
				},
				dir:  sub,
				spec: spec,
			}
			h.mu.Lock()
			h.plugins[spec.ID] = mp
			h.mu.Unlock()
			continue
		}

		if ok {
			existing.mu.Lock()
			isRunningProcess := existing.info.Transport == "process" && existing.info.Status == "running"
			isRemote := existing.info.Transport == "remote"
			existing.mu.Unlock()
			if isRunningProcess || isRemote {
				continue
			}
			h.mu.Lock()
			delete(h.plugins, spec.ID)
			h.mu.Unlock()
			h.stopPlugin(existing)
		}
		_ = h.startProcessPlugin(ctx, sub, spec)
	}

	// Stop local process plugins whose directories were removed
	var removed []*managedPlugin
	h.mu.Lock()
	for id, p := range h.plugins {
		p.mu.Lock()
		isProcess := p.info.Transport == "process"
		p.mu.Unlock()
		if isProcess {
			if _, stillThere := discovered[id]; !stillThere {
				removed = append(removed, p)
				delete(h.plugins, id)
			}
		}
	}
	h.mu.Unlock()
	for _, p := range removed {
		h.stopPlugin(p)
	}
	return nil
}

func killAndWait(cmd *exec.Cmd, waitTimeout time.Duration) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(waitTimeout):
	}
}

func (h *Host) startProcessPlugin(ctx context.Context, dir string, spec PluginYAML) error {
	h.mu.Lock()
	saved, hasSaved := h.savedStates[spec.ID]
	h.mu.Unlock()

	timeoutMS := spec.TimeoutSec * 1000
	if timeoutMS <= 0 {
		timeoutMS = 30000
	}
	priority := 100
	failPolicy := "open"
	opts := map[string]any{}
	if hasSaved {
		if saved.TimeoutMS > 0 {
			timeoutMS = saved.TimeoutMS
		}
		if saved.Priority >= 0 {
			priority = saved.Priority
		}
		if saved.FailPolicy != "" {
			failPolicy = saved.FailPolicy
		}
		opts = cloneOptions(saved.Options)
	}

	token := driver.RandomHex(16)
	sock := filepath.Join(os.TempDir(), fmt.Sprintf("vg-p-%s-%s.sock", sanitizeShort(spec.ID), driver.RandomHex(4)))
	_ = os.Remove(sock)

	cli := newUnixClient(sock, token, time.Duration(timeoutMS)*time.Millisecond)
	cli.SetOptions(opts)

	mp := &managedPlugin{
		info: Info{
			ID:              spec.ID,
			Name:            firstNonEmpty(spec.Name, spec.ID),
			ProtocolVersion: "1",
			Roles:           []string{"driver"},
			Transport:       "process",
			Source:          "dir",
			Enabled:         true,
			Status:          "starting",
			Endpoint:        "unix://" + sock,
			Priority:        priority,
			TimeoutMS:       timeoutMS,
			FailPolicy:      failPolicy,
			Options:         opts,
		},
		dir:      dir,
		spec:     spec,
		client:   cli,
		driverID: spec.ID,
		socket:   sock,
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}

	failStart := func(err error) error {
		mp.mu.Lock()
		mp.info.Status = "error"
		mp.info.Error = err.Error()
		mp.driverID = ""
		cmd := mp.cmd
		socketPath := mp.socket
		mp.mu.Unlock()
		killAndWait(cmd, time.Second)
		cli.CloseIdleConnections()
		_ = os.Remove(socketPath)
		close(mp.doneCh)
		h.mu.Lock()
		h.plugins[spec.ID] = mp
		h.mu.Unlock()
		return err
	}

	if err := h.spawnChild(mp, token); err != nil {
		return failStart(err)
	}

	manifest, err := waitForManifest(ctx, cli, spec.ID, spec.Name, 10*time.Second)
	if err != nil {
		return failStart(err)
	}
	cli.SetManifest(manifest)

	driverID := ""
	if hasRole(manifest.Roles, "driver") {
		if rerr := h.reg.RegisterPlugin(cli); rerr != nil {
			return failStart(rerr)
		}
		driverID = manifest.ID
	}

	mp.mu.Lock()
	applyManifestToInfo(&mp.info, manifest)
	if !hasSaved && spec.TimeoutSec <= 0 && !hasRole(manifest.Roles, "driver") && hasRole(manifest.Roles, "middleware") {
		mp.info.TimeoutMS = 500
		cli.SetTimeout(500 * time.Millisecond)
	}
	mp.info.Status = "running"
	mp.info.Error = ""
	mp.driverID = driverID
	mp.mu.Unlock()

	h.mu.Lock()
	h.plugins[spec.ID] = mp
	h.mu.Unlock()

	go h.supervise(mp, token)
	return nil
}

func (h *Host) spawnChild(mp *managedPlugin, token string) error {
	mp.mu.Lock()
	socketPath := mp.socket
	mp.mu.Unlock()
	_ = os.Remove(socketPath)

	cmd := exec.Command(mp.spec.Command[0], mp.spec.Command[1:]...)
	cmd.Dir = mp.dir
	env := append([]string{}, os.Environ()...)
	env = append(env,
		"DOLPHIN_PLUGIN_ID="+mp.spec.ID,
		"DOLPHIN_PLUGIN_SOCKET="+socketPath,
		"DOLPHIN_PLUGIN_TOKEN="+token,
	)
	for k, v := range mp.spec.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	cmd.Stdout = io.Discard
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	mp.mu.Lock()
	mp.cmd = cmd
	mp.mu.Unlock()
	return nil
}

func (h *Host) supervise(mp *managedPlugin, token string) {
	defer close(mp.doneCh)
	backoff := time.Second
	failures := 0
	for {
		mp.mu.Lock()
		cmd := mp.cmd
		socketPath := mp.socket
		mp.mu.Unlock()
		if cmd == nil {
			return
		}
		err := cmd.Wait()
		mp.mu.Lock()
		if mp.cmd == cmd {
			mp.cmd = nil
		}
		mp.mu.Unlock()
		select {
		case <-mp.stopCh:
			_ = os.Remove(socketPath)
			return
		default:
		}

		failures++
		mp.mu.Lock()
		pluginID := mp.info.ID
		if failures > maxConsecutiveRestarts {
			mp.info.Status = "error"
			mp.info.Error = fmt.Sprintf("plugin crashed %d consecutive times; supervisor stopped (last error: %v)", failures, err)
			driverID := mp.driverID
			mp.driverID = ""
			mp.mu.Unlock()
			if driverID != "" && mp.client != nil {
				h.reg.UnregisterIf(driverID, mp.client)
			}
			_ = os.Remove(socketPath)
			slog.Error("local plugin exceeded max consecutive restarts", "plugin", pluginID, "failures", failures, "error", err)
			return
		}
		mp.info.Status = "restarting"
		if err != nil {
			mp.info.Error = err.Error()
		}
		mp.mu.Unlock()

		slog.Warn("local plugin exited unexpectedly, restarting", "plugin", pluginID, "attempt", failures, "error", err, "backoff", backoff)
		for {
			select {
			case <-mp.stopCh:
				_ = os.Remove(socketPath)
				return
			case <-time.After(backoff):
			}
			if backoff < 10*time.Second {
				backoff *= 2
			}
			if serr := h.spawnChild(mp, token); serr != nil {
				failures++
				mp.mu.Lock()
				mp.info.Status = "error"
				mp.info.Error = serr.Error()
				if failures > maxConsecutiveRestarts {
					driverID := mp.driverID
					mp.driverID = ""
					mp.mu.Unlock()
					if driverID != "" && mp.client != nil {
						h.reg.UnregisterIf(driverID, mp.client)
					}
					_ = os.Remove(socketPath)
					slog.Error("local plugin failed to respawn after max retries", "plugin", pluginID, "failures", failures, "error", serr)
					return
				}
				mp.mu.Unlock()
				continue
			}
			break
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		m, merr := waitForManifest(ctx, mp.client, mp.spec.ID, mp.spec.Name, 10*time.Second)
		cancel()
		if merr == nil {
			backoff = time.Second
			failures = 0
			h.mu.Lock()
			stillManaged := !h.closed && h.plugins[mp.spec.ID] == mp
			if stillManaged {
				mp.mu.Lock()
				h.applyLiveManifestLocked(mp, m)
				mp.mu.Unlock()
			}
			h.mu.Unlock()
		} else {
			mp.mu.Lock()
			mp.info.Status = "error"
			mp.info.Error = merr.Error()
			hung := mp.cmd
			mp.mu.Unlock()
			if hung != nil && hung.Process != nil {
				_ = hung.Process.Kill()
			}
		}
	}
}

func (h *Host) stopPluginLocked(p *managedPlugin) {
	p.mu.Lock()
	driverID := p.driverID
	cmd := p.cmd
	if p.stopCh != nil {
		select {
		case <-p.stopCh:
		default:
			close(p.stopCh)
		}
	}
	p.mu.Unlock()
	if driverID != "" && p.client != nil {
		h.reg.UnregisterIf(driverID, p.client)
	}
	if p.client != nil {
		p.client.CloseIdleConnections()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
	}
}

func (h *Host) stopPlugin(p *managedPlugin) {
	h.stopPluginLocked(p)
	p.mu.Lock()
	doneCh := p.doneCh
	socketPath := p.socket
	p.mu.Unlock()
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(800 * time.Millisecond):
			p.mu.Lock()
			cmd := p.cmd
			p.mu.Unlock()
			if cmd != nil && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			select {
			case <-doneCh:
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	if socketPath != "" {
		_ = os.Remove(socketPath)
	}
}

func applyManifestToInfo(info *Info, m driver.Manifest) {
	if m.ID != "" {
		info.ID = m.ID
	}
	if m.Name != "" {
		info.Name = m.Name
	}
	info.Description = m.Description
	info.ProtocolVersion = firstNonEmpty(m.ProtocolVersion, "1")
	if len(m.Roles) > 0 {
		info.Roles = slices.Clone(m.Roles)
	} else {
		info.Roles = []string{"driver"}
	}
	if len(m.OptionsSchema) > 0 {
		info.OptionsSchema = slices.Clone(m.OptionsSchema)
	} else {
		info.OptionsSchema = nil
	}
}

func clonePluginInfo(in Info) Info {
	cp := in
	if len(in.Roles) > 0 {
		cp.Roles = slices.Clone(in.Roles)
	} else {
		cp.Roles = []string{"driver"}
	}
	cp.Options = cloneOptions(in.Options)
	if len(in.OptionsSchema) > 0 {
		cp.OptionsSchema = slices.Clone(in.OptionsSchema)
	}
	return cp
}

func cloneOptions(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

func waitForManifest(ctx context.Context, cli *Client, id, name string, maxWait time.Duration) (driver.Manifest, error) {
	deadline := time.Now().Add(maxWait)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return driver.Manifest{}, ctx.Err()
		}
		tctx, cancel := context.WithTimeout(ctx, time.Second)
		m, err := cli.ProbeManifest(tctx, id, name)
		cancel()
		if err == nil {
			return m, nil
		}
		lastErr = err
		time.Sleep(80 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = errors.New("timed out waiting for plugin /manifest")
	}
	return driver.Manifest{}, lastErr
}

func sanitizeShort(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
		if b.Len() >= 12 {
			break
		}
	}
	if b.Len() == 0 {
		return "plug"
	}
	return b.String()
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

var _ Controller = (*Host)(nil)
