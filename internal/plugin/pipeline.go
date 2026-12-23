package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"dolphin/internal/driver"
	"dolphin/internal/httpx"
)

type activeMiddleware struct {
	id         string
	priority   int
	timeoutMS  int
	failPolicy string
	client     *Client
}

type activeHook struct {
	id        string
	timeoutMS int
	client    *Client
}

type hookDispatch struct {
	pluginID string
	client   *Client
	timeout  time.Duration
	event    string
	data     any
}

type middlewareResponse struct {
	Action  string          `json:"action"` // continue | modify | reject
	Patch   json.RawMessage `json:"patch,omitempty"`
	Status  int             `json:"status,omitempty"`
	Code    string          `json:"code,omitempty"`
	Message string          `json:"message,omitempty"`
}

type beforeRoutePatch struct {
	Model        *string        `json:"model,omitempty"`
	Voice        *string        `json:"voice,omitempty"`
	Input        *string        `json:"input,omitempty"`
	InputFormat  *string        `json:"input_format,omitempty"`
	Speed        *float64       `json:"speed,omitempty"`
	Language     *string        `json:"language,omitempty"`
	Instructions *string        `json:"instructions,omitempty"`
	Prompt       *string        `json:"prompt,omitempty"`
	Extra        map[string]any `json:"extra,omitempty"`
}

type afterASRPatch struct {
	Text     *string           `json:"text,omitempty"`
	Language *string           `json:"language,omitempty"`
	Segments *[]driver.Segment `json:"segments,omitempty"`
}

func hasRole(roles []string, target string) bool {
	if len(roles) == 0 {
		return target == "driver"
	}
	return slices.Contains(roles, target)
}

func (h *Host) snapshotMiddlewares() []activeMiddleware {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.plugins) == 0 {
		return nil
	}
	var out []activeMiddleware
	for _, p := range h.plugins {
		p.mu.Lock()
		ok := p.info.Enabled && p.info.Status == "running" && hasRole(p.info.Roles, "middleware") && p.client != nil
		if ok {
			out = append(out, activeMiddleware{
				id:         p.info.ID,
				priority:   p.info.Priority,
				timeoutMS:  p.info.TimeoutMS,
				failPolicy: firstNonEmpty(p.info.FailPolicy, "open"),
				client:     p.client,
			})
		}
		p.mu.Unlock()
	}
	if len(out) > 1 {
		sort.Slice(out, func(i, j int) bool {
			if out[i].priority != out[j].priority {
				return out[i].priority < out[j].priority
			}
			return out[i].id < out[j].id
		})
	}
	return out
}

func runMiddlewareChain[T any](
	ctx context.Context,
	mws []activeMiddleware,
	seam, path string,
	in T,
	applyPatch func(T, json.RawMessage) (T, error),
) (T, error) {
	cur := in
	for _, mw := range mws {
		timeout := time.Duration(mw.timeoutMS) * time.Millisecond
		if timeout <= 0 {
			timeout = 500 * time.Millisecond
		}
		mwCtx, cancel := context.WithTimeout(ctx, timeout)
		resp, supported, err := mw.client.callMiddleware(mwCtx, path, cur)
		cancel()
		if err != nil {
			slog.Warn("plugin middleware failed", "plugin", mw.id, "seam", seam, "fail_policy", mw.failPolicy, "error", err)
			if mw.failPolicy == "closed" {
				return cur, httpx.Fail(503, "PLUGIN_MIDDLEWARE_ERROR", fmt.Sprintf("插件中间件 %s 执行失败: %v", mw.id, err))
			}
			continue
		}
		if !supported {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(resp.Action)) {
		case "", "continue":
			continue
		case "reject":
			return cur, rejectError(resp)
		case "modify":
			next, perr := applyPatch(cur, resp.Patch)
			if perr != nil {
				slog.Warn("plugin middleware invalid patch", "plugin", mw.id, "seam", seam, "fail_policy", mw.failPolicy, "error", perr)
				if mw.failPolicy == "closed" {
					return cur, httpx.Fail(503, "PLUGIN_MIDDLEWARE_ERROR", fmt.Sprintf("插件中间件 %s 返回了无效 patch: %v", mw.id, perr))
				}
				continue
			}
			cur = next
		default:
			slog.Warn("plugin middleware unknown action", "plugin", mw.id, "seam", seam, "action", resp.Action, "fail_policy", mw.failPolicy)
			if mw.failPolicy == "closed" {
				return cur, httpx.Fail(503, "PLUGIN_MIDDLEWARE_ERROR", fmt.Sprintf("插件中间件 %s 返回了未知 action: %s", mw.id, resp.Action))
			}
		}
	}
	return cur, nil
}

func (h *Host) RunBeforeRoute(ctx context.Context, in BeforeRouteInput) (BeforeRouteInput, error) {
	mws := h.snapshotMiddlewares()
	if len(mws) == 0 {
		return in, nil
	}
	return runMiddlewareChain(ctx, mws, "before_route", "/middleware/before-route", in, applyBeforeRoutePatch)
}

func (h *Host) RunAfterASR(ctx context.Context, in AfterASRInput) (AfterASRInput, error) {
	mws := h.snapshotMiddlewares()
	if len(mws) == 0 {
		return in, nil
	}
	return runMiddlewareChain(ctx, mws, "after_asr", "/middleware/after-asr", in, applyAfterASRPatch)
}

func (h *Host) EmitHookEvent(event string, data any) {
	if strings.TrimSpace(event) == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.plugins) == 0 {
		return
	}
	var hooks []activeHook
	for _, p := range h.plugins {
		p.mu.Lock()
		ok := p.info.Enabled && p.info.Status == "running" && hasRole(p.info.Roles, "hook") && p.client != nil
		if ok {
			hooks = append(hooks, activeHook{
				id:        p.info.ID,
				timeoutMS: p.info.TimeoutMS,
				client:    p.client,
			})
		}
		p.mu.Unlock()
	}
	if len(hooks) == 0 {
		return
	}
	if !h.eventWorkerStarted {
		h.eventWorkerStarted = true
		h.eventWG.Add(1)
		go h.runEventWorker()
	}
	for _, hk := range hooks {
		timeout := time.Duration(hk.timeoutMS) * time.Millisecond
		if timeout <= 0 || timeout > 10*time.Second {
			timeout = 5 * time.Second
		}
		select {
		case h.eventCh <- hookDispatch{
			pluginID: hk.id,
			client:   hk.client,
			timeout:  timeout,
			event:    event,
			data:     data,
		}:
		default:
			h.droppedEvents.Add(1)
			slog.Warn("plugin hook event queue full, dropping event", "plugin", hk.id, "event", event)
		}
	}
}

func (h *Host) DroppedHookEvents() int64 {
	return h.droppedEvents.Load()
}

func (h *Host) runEventWorker() {
	defer h.eventWG.Done()
	for {
		select {
		case <-h.eventStopCh:
			return
		case d := <-h.eventCh:
			ctx, cancel := context.WithTimeout(context.Background(), d.timeout)
			if err := d.client.postHookEvent(ctx, d.event, d.data); err != nil {
				slog.Warn("plugin hook delivery failed", "plugin", d.pluginID, "event", d.event, "error", err)
			}
			cancel()
		}
	}
}

func (c *Client) optionsSnapshot() map[string]any {
	c.manifestMu.RLock()
	defer c.manifestMu.RUnlock()
	if len(c.options) == 0 {
		return nil
	}
	return cloneOptions(c.options)
}

func (c *Client) callMiddleware(ctx context.Context, path string, input any) (middlewareResponse, bool, error) {
	envelope := map[string]any{"input": input}
	if opts := c.optionsSnapshot(); len(opts) > 0 {
		envelope["plugin_options"] = opts
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return middlewareResponse{}, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return middlewareResponse{}, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return middlewareResponse{}, false, err
	}
	defer resp.Body.Close()
	if isUnsupportedStatus(resp.StatusCode) {
		return middlewareResponse{}, false, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return middlewareResponse{}, true, err
	}
	if resp.StatusCode != 200 {
		return middlewareResponse{}, true, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out middlewareResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return middlewareResponse{}, true, fmt.Errorf("decode middleware response: %w", err)
	}
	return out, true, nil
}

func (c *Client) postHookEvent(ctx context.Context, event string, data any) error {
	envelope := map[string]any{
		"event": event,
		"data":  data,
	}
	if opts := c.optionsSnapshot(); len(opts) > 0 {
		envelope["plugin_options"] = opts
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/hook/event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.applyAuth(req)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if isUnsupportedStatus(resp.StatusCode) {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func rejectError(resp middlewareResponse) error {
	status := resp.Status
	if status < 400 || status > 599 {
		status = 400
	}
	code := strings.TrimSpace(resp.Code)
	if code == "" {
		code = "REJECTED_BY_PLUGIN"
	}
	msg := strings.TrimSpace(resp.Message)
	if msg == "" {
		msg = "请求被插件中间件拒绝"
	}
	return httpx.Fail(status, code, msg)
}

func applyBeforeRoutePatch(cur BeforeRouteInput, raw json.RawMessage) (BeforeRouteInput, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return cur, nil
	}
	var p beforeRoutePatch
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&p); err != nil {
		return cur, err
	}
	next := cur
	if p.Model != nil {
		next.Model = strings.TrimSpace(*p.Model)
	}
	if p.Voice != nil {
		next.Voice = *p.Voice
	}
	if p.Input != nil {
		next.Input = *p.Input
	}
	if p.InputFormat != nil {
		next.InputFormat = strings.TrimSpace(*p.InputFormat)
	}
	if p.Speed != nil {
		v := *p.Speed
		next.Speed = &v
	}
	if p.Language != nil {
		next.Language = strings.TrimSpace(*p.Language)
	}
	if p.Instructions != nil {
		next.Instructions = *p.Instructions
	}
	if p.Prompt != nil {
		next.Prompt = *p.Prompt
	}
	if p.Extra != nil {
		merged := map[string]any{}
		for k, v := range cur.Extra {
			merged[k] = v
		}
		for k, v := range p.Extra {
			if v == nil {
				delete(merged, k)
			} else {
				merged[k] = v
			}
		}
		next.Extra = merged
	}
	if next.Model == "" {
		return cur, errors.New("patch cleared required field model")
	}
	return next, nil
}

func applyAfterASRPatch(cur AfterASRInput, raw json.RawMessage) (AfterASRInput, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return cur, nil
	}
	var p afterASRPatch
	if err := json.Unmarshal(raw, &p); err != nil {
		return cur, err
	}
	next := cur
	if p.Text != nil {
		next.Text = *p.Text
	}
	if p.Language != nil {
		next.Language = strings.TrimSpace(*p.Language)
	}
	if p.Segments != nil {
		next.Segments = *p.Segments
	}
	return next, nil
}
