package runtime

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"dolphin/internal/httpx"
	"dolphin/internal/store"
)

type RouteContext struct {
	APIKeyID   string
	Language   string
	Mode       string
	Chars      int
	Diarize    bool
	Timestamps bool
}

type routeContextKey struct{}

func WithRouteContext(ctx context.Context, rctx RouteContext) context.Context {
	return context.WithValue(ctx, routeContextKey{}, rctx)
}

func RouteContextFrom(ctx context.Context) RouteContext {
	if v, ok := ctx.Value(routeContextKey{}).(RouteContext); ok {
		return v
	}
	return RouteContext{}
}

type RouteAttempt struct {
	ProviderID string `json:"provider_id"`
	Model      string `json:"model"`
	Status     int    `json:"status"`
	Error      string `json:"error,omitempty"`
	TTFAMs     int    `json:"ttfa_ms,omitempty"`
}

type SimulatedCandidate struct {
	ProviderID string  `json:"provider_id"`
	ModelID    string  `json:"model_id"`
	Model      string  `json:"model"`
	AccountID  string  `json:"account_id,omitempty"`
	VoiceID    string  `json:"voice_id,omitempty"`
	Weight     int     `json:"weight"`
	EWMATTFAMS float64 `json:"ewma_ttfa_ms"`
}

type RouteSimulation struct {
	RouteID      string               `json:"route_id"`
	Type         string               `json:"type"`
	Strategy     string               `json:"strategy"`
	PinnedTarget string               `json:"pinned_target,omitempty"`
	MatchedRule  string               `json:"matched_rule,omitempty"`
	RuleAction   string               `json:"rule_action,omitempty"`
	Candidates   []SimulatedCandidate `json:"candidates"`
}

type ExecutionMeta struct {
	ProviderID    string
	ModelPublicID string
	ModelID       string
	DriverID      string
	AccountID     string
	VoiceID       string
	RouteID       string
	MatchedRule   string
	Attempts      []RouteAttempt
	TTFAMs        int
	MaxAudioMS    int
	IgnoredParams []string
}

type routeCandidate struct {
	model       *ResolvedModel
	accountID   string
	voiceID     string
	weight      int
	route       bool
	routeID     string
	matchedRule string
	ignore      bool
}

func (c routeCandidate) key() string {
	return c.model.PublicID + "\x00" + c.accountID + "\x00" + c.voiceID
}

// DefaultTTSMode picks "stream" when the resolved model (or route targets) supports streaming, else "sync".
func (s *Scheduler) DefaultTTSMode(modelID string) string {
	snap := s.Manager.Current()
	if rm, ok := snap.Models[modelID]; ok {
		if len(rm.Spec.Modes) == 0 || slices.Contains(rm.Spec.Modes, "stream") {
			return "stream"
		}
		return "sync"
	}
	if rt, ok := snap.Routes[modelID]; ok && len(rt.Targets) > 0 {
		if rt.PinnedTarget != "" {
			for _, t := range rt.Targets {
				if t.Ref() == rt.PinnedTarget || t.Model.PublicID == rt.PinnedTarget {
					if len(t.Model.Spec.Modes) == 0 || slices.Contains(t.Model.Spec.Modes, "stream") {
						return "stream"
					}
					return "sync"
				}
			}
		}
		if len(rt.Rules) == 0 {
			for _, t := range rt.Targets {
				if len(t.Model.Spec.Modes) > 0 && !slices.Contains(t.Model.Spec.Modes, "stream") {
					return "sync"
				}
			}
			return "stream"
		}
		if len(rt.Targets[0].Model.Spec.Modes) == 0 || slices.Contains(rt.Targets[0].Model.Spec.Modes, "stream") {
			return "stream"
		}
		return "sync"
	}
	return "stream"
}

func matchLangToken(ruleLang, reqLang string) bool {
	a := strings.ToLower(strings.TrimSpace(ruleLang))
	b := strings.ToLower(strings.TrimSpace(reqLang))
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	return strings.HasPrefix(b, a+"-") || strings.HasPrefix(b, a+"_")
}

func matchesRule(m store.RouteRuleMatch, rctx RouteContext) bool {
	if len(m.Languages) > 0 {
		if strings.TrimSpace(rctx.Language) == "" {
			return false
		}
		ok := false
		for _, lang := range m.Languages {
			if matchLangToken(lang, rctx.Language) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(m.Modes) > 0 {
		ok := false
		for _, mode := range m.Modes {
			if strings.EqualFold(strings.TrimSpace(mode), strings.TrimSpace(rctx.Mode)) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if m.MinChars > 0 && rctx.Chars < m.MinChars {
		return false
	}
	if m.MaxChars > 0 && rctx.Chars > m.MaxChars {
		return false
	}
	if m.Diarize != nil && rctx.Diarize != *m.Diarize {
		return false
	}
	if m.Timestamps != nil && rctx.Timestamps != *m.Timestamps {
		return false
	}
	if len(m.APIKeyIDs) > 0 {
		if strings.TrimSpace(rctx.APIKeyID) == "" {
			return false
		}
		if !slices.Contains(m.APIKeyIDs, strings.TrimSpace(rctx.APIKeyID)) {
			return false
		}
	}
	return true
}

func (s *Scheduler) makeCandidate(rt *ResolvedRoute, t ResolvedRouteTarget, reqVoice, matchedRule string) routeCandidate {
	v := t.VoiceID
	if v == "" {
		v = reqVoice
	}
	w := t.Weight
	if w <= 0 {
		w = 1
	}
	return routeCandidate{
		model:       t.Model,
		accountID:   t.AccountID,
		voiceID:     v,
		weight:      w,
		route:       true,
		routeID:     rt.ID,
		matchedRule: matchedRule,
		ignore:      rt.OnUnsupportedParam != "error",
	}
}

func (s *Scheduler) evaluateRoute(rt *ResolvedRoute, reqVoice string, rctx RouteContext, mutate bool) ([]routeCandidate, string, string, error) {
	if rt.PinnedTarget != "" {
		for _, t := range rt.Targets {
			if t.Ref() == rt.PinnedTarget || t.Model.PublicID == rt.PinnedTarget {
				return []routeCandidate{s.makeCandidate(rt, t, reqVoice, "manual_pin")}, "manual_pin", "only", nil
			}
		}
		return nil, "manual_pin", "only", httpx.Fail(503, "ROUTE_PIN_UNAVAILABLE", "路由 "+rt.ID+" 锁定的目标不可用: "+rt.PinnedTarget)
	}

	for idx, rule := range rt.Rules {
		if !matchesRule(rule.Match, rctx) {
			continue
		}
		label := rule.Name
		if label == "" {
			label = fmt.Sprintf("rule#%d", idx+1)
		}
		primary := s.makeCandidate(rt, rule.Target, reqVoice, label)
		if rule.Action == "only" {
			return []routeCandidate{primary}, label, "only", nil
		}
		rest := make([]routeCandidate, 0, len(rt.Targets))
		for _, t := range rt.Targets {
			cand := s.makeCandidate(rt, t, reqVoice, label)
			if cand.key() == primary.key() {
				continue
			}
			rest = append(rest, cand)
		}
		s.orderCandidates(rt.ID, rest, rt.Strategy, mutate)
		return append([]routeCandidate{primary}, rest...), label, "prefer", nil
	}

	cands := make([]routeCandidate, 0, len(rt.Targets))
	for _, t := range rt.Targets {
		cands = append(cands, s.makeCandidate(rt, t, reqVoice, ""))
	}
	s.orderCandidates(rt.ID, cands, rt.Strategy, mutate)
	return cands, "", "", nil
}

func (s *Scheduler) SimulateRoute(routeID, reqVoice string, rctx RouteContext) (RouteSimulation, error) {
	snap := s.Manager.Current()
	rt, ok := snap.Routes[routeID]
	if !ok {
		return RouteSimulation{}, httpx.Fail(404, "ROUTE_NOT_FOUND", "路由未启用或不存在: "+routeID)
	}
	cands, matchedRule, ruleAction, err := s.evaluateRoute(rt, reqVoice, rctx, false)
	if err != nil {
		return RouteSimulation{}, err
	}
	sim := RouteSimulation{
		RouteID:      rt.ID,
		Type:         rt.Type,
		Strategy:     rt.Strategy,
		PinnedTarget: rt.PinnedTarget,
		MatchedRule:  matchedRule,
		RuleAction:   ruleAction,
		Candidates:   make([]SimulatedCandidate, 0, len(cands)),
	}
	for _, c := range cands {
		sim.Candidates = append(sim.Candidates, SimulatedCandidate{
			ProviderID: c.model.ProviderID,
			ModelID:    c.model.ModelID,
			Model:      c.model.PublicID,
			AccountID:  c.accountID,
			VoiceID:    c.voiceID,
			Weight:     c.weight,
			EWMATTFAMS: s.latency(c.model.PublicID),
		})
	}
	return sim, nil
}

func (s *Scheduler) resolveCandidates(snap *Snapshot, op, modelID, voiceID string, rctx RouteContext) ([]routeCandidate, error) {
	label := "ASR 语音识别"
	if op == "tts" {
		label = "TTS 语音合成"
	}
	if rm, ok := snap.Models[modelID]; ok {
		if rm.Operation != op {
			return nil, httpx.Invalid("模型 " + modelID + " 不是 " + label + "模型")
		}
		return []routeCandidate{{model: rm, voiceID: voiceID, weight: 1}}, nil
	}
	if rt, ok := snap.Routes[modelID]; ok {
		if rt.Type != op {
			return nil, httpx.Invalid("路由 " + modelID + " 不是 " + label + "路由")
		}
		cands, _, _, err := s.evaluateRoute(rt, voiceID, rctx, true)
		return cands, err
	}
	return nil, httpx.Fail(404, "MODEL_NOT_FOUND", "模型未启用或不存在: "+modelID)
}

// pickWeightedPrimary runs smooth weighted round-robin (SWRR) across cands.
// When mutate is false (simulation), it computes the next pick without mutating live weights.
func (s *Scheduler) pickWeightedPrimary(routeID string, cands []routeCandidate, mutate bool) int {
	if len(cands) <= 1 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	curMap, ok := s.routeSWRR[routeID]
	if !ok {
		curMap = map[string]int{}
		if mutate {
			s.routeSWRR[routeID] = curMap
		}
	}
	total := 0
	bestIdx := 0
	bestVal := 0
	nextVals := make([]int, len(cands))
	for i, c := range cands {
		w := c.weight
		if w <= 0 {
			w = 1
		}
		total += w
		val := curMap[c.key()] + w
		nextVals[i] = val
		if i == 0 || val > bestVal {
			bestVal = val
			bestIdx = i
		}
	}
	if mutate {
		for i, c := range cands {
			v := nextVals[i]
			if i == bestIdx {
				v -= total
			}
			curMap[c.key()] = v
		}
	}
	return bestIdx
}

func (s *Scheduler) orderCandidates(routeID string, cands []routeCandidate, strategy string, mutate bool) {
	if len(cands) <= 1 {
		return
	}
	switch strategy {
	case "weight":
		best := s.pickWeightedPrimary(routeID, cands, mutate)
		if best > 0 {
			picked := cands[best]
			copy(cands[1:best+1], cands[0:best])
			cands[0] = picked
		}
	case "lowest_ttfa":
		sort.SliceStable(cands, func(i, j int) bool {
			return s.latency(cands[i].model.PublicID) < s.latency(cands[j].model.PublicID)
		})
	}
}
