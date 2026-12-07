package plugin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	"voice-gateway/internal/config"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/server"
)

// PluginYAML describes a local subprocess plugin discovered inside <plugins.dir>/<subdir>/plugin.yaml.
type PluginYAML struct {
	ID         string            `yaml:"id"`
	Name       string            `yaml:"name"`
	Command    []string          `yaml:"command"`
	Env        map[string]string `yaml:"env,omitempty"`
	TimeoutSec int               `yaml:"timeout_sec,omitempty"`
}

type managedPlugin struct {
	info     server.PluginInfo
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

	mu      sync.Mutex
	plugins map[string]*managedPlugin
	closed  bool
}

func NewHost(dir string, remote []config.RemotePluginConfig, reg *driver.Registry) *Host {
	cp := append([]config.RemotePluginConfig(nil), remote...)
	return &Host{
		dir:        strings.TrimSpace(dir),
		reg:        reg,
		initialRem: cp,
		plugins:    map[string]*managedPlugin{},
	}
}

// LoadAll discovers local plugins in dir and connects initial remote plugins.
// Non-fatal plugin failures are recorded in List() so one broken plugin never stops gateway startup.
func (h *Host) LoadAll(ctx context.Context) error {
	if h.dir != "" {
		_ = h.scanDir(ctx)
	}
	for _, rc := range h.initialRem {
		_ = h.AddRemote(ctx, rc)
	}
	return nil
}

func (h *Host) List() []server.PluginInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]server.PluginInfo, 0, len(h.plugins))
	for _, p := range h.plugins {
		p.mu.Lock()
		out = append(out, p.info)
		p.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Reload rescans local plugins dir (starting new ones, stopping removed ones) and re-checks remote plugins.
func (h *Host) Reload(ctx context.Context) error {
	if h.dir != "" {
		if err := h.scanDir(ctx); err != nil {
			return err
		}
	}
	// Refresh manifests for existing remote plugins
	h.mu.Lock()
	remotes := make([]*managedPlugin, 0)
	for _, p := range h.plugins {
		if p.remote != nil {
			remotes = append(remotes, p)
		}
	}
	h.mu.Unlock()

	for _, p := range remotes {
		m, err := p.client.FetchManifest(ctx, p.remote.ID, p.remote.ID)
		p.mu.Lock()
		if err != nil {
			p.info.Status = "error"
			p.info.Error = err.Error()
		} else {
			p.info.Name = m.Name
			p.info.Status = "running"
			p.info.Error = ""
			p.driverID = m.ID
			h.reg.Register(p.client)
		}
		p.mu.Unlock()
	}
	return nil
}

func (h *Host) AddRemote(ctx context.Context, cfg config.RemotePluginConfig) error {
	cfg.ID = strings.TrimSpace(cfg.ID)
	cfg.URL = strings.TrimSpace(cfg.URL)
	if cfg.URL == "" {
		return errors.New("remote plugin url is required")
	}
	timeout := time.Duration(cfg.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cli := newRemoteClient(cfg.URL, cfg.Token, timeout)
	fetchCtx, cancel := context.WithTimeout(ctx, minDuration(timeout, 10*time.Second))
	defer cancel()
	manifest, err := cli.FetchManifest(fetchCtx, cfg.ID, cfg.ID)
	id := cfg.ID
	if manifest.ID != "" {
		id = manifest.ID
	}
	if id == "" {
		return fmt.Errorf("failed to resolve plugin id: %w", err)
	}

	mp := &managedPlugin{
		info: server.PluginInfo{
			ID:       id,
			Name:     manifest.Name,
			Kind:     "remote",
			Status:   "running",
			Endpoint: cfg.URL,
		},
		remote:   &cfg,
		client:   cli,
		driverID: id,
	}
	if err != nil {
		mp.info.Status = "error"
		mp.info.Error = err.Error()
	}

	h.mu.Lock()
	if old, ok := h.plugins[id]; ok {
		h.stopPluginLocked(old)
	}
	h.plugins[id] = mp
	h.mu.Unlock()

	if err != nil {
		return err
	}
	h.reg.Register(cli)
	return nil
}

func (h *Host) RemoveRemote(_ context.Context, id string) error {
	h.mu.Lock()
	p, ok := h.plugins[id]
	if !ok {
		h.mu.Unlock()
		return errors.New("plugin not found: " + id)
	}
	h.stopPluginLocked(p)
	delete(h.plugins, id)
	h.mu.Unlock()
	return nil
}

func (h *Host) Close() {
	h.mu.Lock()
	h.closed = true
	list := make([]*managedPlugin, 0, len(h.plugins))
	for _, p := range h.plugins {
		list = append(list, p)
	}
	h.plugins = map[string]*managedPlugin{}
	h.mu.Unlock()

	for _, p := range list {
		h.stopPlugin(p)
	}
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
		h.mu.Unlock()
		if ok && existing.info.Kind == "process" && existing.info.Status == "running" {
			continue
		}
		if ok {
			h.mu.Lock()
			h.stopPluginLocked(existing)
			delete(h.plugins, spec.ID)
			h.mu.Unlock()
		}
		_ = h.startProcessPlugin(ctx, sub, spec)
	}

	// Stop local process plugins whose directories were removed
	h.mu.Lock()
	for id, p := range h.plugins {
		if p.info.Kind == "process" {
			if _, stillThere := discovered[id]; !stillThere {
				h.stopPluginLocked(p)
				delete(h.plugins, id)
			}
		}
	}
	h.mu.Unlock()
	return nil
}

func (h *Host) startProcessPlugin(ctx context.Context, dir string, spec PluginYAML) error {
	token := randomHex(16)
	// Keep Unix socket path short (<104 chars on macOS)
	sock := filepath.Join(os.TempDir(), fmt.Sprintf("vg-p-%s-%s.sock", sanitizeShort(spec.ID), randomHex(4)))
	_ = os.Remove(sock)

	timeout := time.Duration(spec.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cli := newUnixClient(sock, token, timeout)

	mp := &managedPlugin{
		info: server.PluginInfo{
			ID:       spec.ID,
			Name:     firstNonEmpty(spec.Name, spec.ID),
			Kind:     "process",
			Status:   "starting",
			Endpoint: "unix://" + sock,
		},
		dir:      dir,
		spec:     spec,
		client:   cli,
		driverID: spec.ID,
		socket:   sock,
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}

	if err := h.spawnChild(mp, token); err != nil {
		mp.info.Status = "error"
		mp.info.Error = err.Error()
		close(mp.doneCh)
		h.mu.Lock()
		h.plugins[spec.ID] = mp
		h.mu.Unlock()
		return err
	}

	// Wait for /manifest readiness (up to 10s)
	manifest, err := waitForManifest(ctx, cli, spec.ID, spec.Name, 10*time.Second)
	if err != nil {
		mp.mu.Lock()
		mp.info.Status = "error"
		mp.info.Error = err.Error()
		cmd := mp.cmd
		mp.mu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		_ = os.Remove(mp.socket)
		close(mp.doneCh)
		h.mu.Lock()
		h.plugins[spec.ID] = mp
		h.mu.Unlock()
		return err
	}

	mp.mu.Lock()
	mp.info.ID = manifest.ID
	mp.info.Name = manifest.Name
	mp.info.Status = "running"
	mp.info.Error = ""
	mp.driverID = manifest.ID
	mp.mu.Unlock()

	h.mu.Lock()
	h.plugins[manifest.ID] = mp
	h.mu.Unlock()
	h.reg.Register(cli)

	go h.supervise(mp, token)
	return nil
}

func (h *Host) spawnChild(mp *managedPlugin, token string) error {
	_ = os.Remove(mp.socket)
	cmd := exec.Command(mp.spec.Command[0], mp.spec.Command[1:]...)
	cmd.Dir = mp.dir
	env := append([]string{}, os.Environ()...)
	env = append(env,
		"VG_PLUGIN_ID="+mp.spec.ID,
		"VG_PLUGIN_SOCKET="+mp.socket,
		"VG_PLUGIN_TOKEN="+token,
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
	for {
		mp.mu.Lock()
		cmd := mp.cmd
		mp.mu.Unlock()
		if cmd == nil {
			return
		}
		err := cmd.Wait()
		select {
		case <-mp.stopCh:
			_ = os.Remove(mp.socket)
			return
		default:
		}

		mp.mu.Lock()
		mp.info.Status = "restarting"
		if err != nil {
			mp.info.Error = err.Error()
		}
		mp.mu.Unlock()

		slog.Warn("local plugin exited unexpectedly, restarting", "plugin", mp.info.ID, "error", err, "backoff", backoff)
		select {
		case <-mp.stopCh:
			_ = os.Remove(mp.socket)
			return
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}

		if err := h.spawnChild(mp, token); err != nil {
			mp.mu.Lock()
			mp.info.Status = "error"
			mp.info.Error = err.Error()
			mp.mu.Unlock()
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		m, merr := waitForManifest(ctx, mp.client, mp.spec.ID, mp.spec.Name, 10*time.Second)
		cancel()
		if merr == nil {
			backoff = time.Second
			mp.mu.Lock()
			mp.info.Name = m.Name
			mp.info.Status = "running"
			mp.info.Error = ""
			mp.mu.Unlock()
			h.reg.Register(mp.client)
		}
	}
}

func (h *Host) stopPluginLocked(p *managedPlugin) {
	if p.driverID != "" {
		h.reg.Unregister(p.driverID)
	}
	if p.stopCh != nil {
		select {
		case <-p.stopCh:
		default:
			close(p.stopCh)
		}
	}
	p.mu.Lock()
	cmd := p.cmd
	p.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
	}
}

func (h *Host) stopPlugin(p *managedPlugin) {
	h.stopPluginLocked(p)
	if p.doneCh != nil {
		select {
		case <-p.doneCh:
		case <-time.After(800 * time.Millisecond):
			p.mu.Lock()
			cmd := p.cmd
			p.mu.Unlock()
			if cmd != nil && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			select {
			case <-p.doneCh:
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	if p.socket != "" {
		_ = os.Remove(p.socket)
	}
}

func waitForManifest(ctx context.Context, cli *Client, id, name string, maxWait time.Duration) (driver.Manifest, error) {
	deadline := time.Now().Add(maxWait)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return driver.Manifest{}, ctx.Err()
		}
		tctx, cancel := context.WithTimeout(ctx, time.Second)
		m, err := cli.FetchManifest(tctx, id, name)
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

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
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

var _ server.PluginController = (*Host)(nil)
