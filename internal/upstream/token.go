package upstream

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

type Token struct {
	Value  string
	Expiry time.Time
}

type cachedToken struct {
	Token
	refreshAt time.Time
	retryAt   time.Time
}

type TokenManager struct {
	mu     sync.Mutex
	tokens map[string]cachedToken
	group  singleflight.Group
	now    func() time.Time
}

func NewTokenManager() *TokenManager {
	return &TokenManager{tokens: map[string]cachedToken{}, now: time.Now}
}

// Get returns a cached token for credential, refreshing proactively in the background
// once past refreshAt and deduplicating concurrent fetches via singleflight.
func (m *TokenManager) Get(ctx context.Context, credential string, fetch func(context.Context) (Token, error)) (string, error) {
	m.mu.Lock()
	now := m.now()
	old := m.tokens[credential]
	valid := old.Value != "" && now.Before(old.Expiry)
	shouldRefresh := !valid || (!now.Before(old.refreshAt) && !now.Before(old.retryAt))
	if valid && shouldRefresh {
		old.retryAt = now.Add(time.Second)
		m.tokens[credential] = old
	}
	m.mu.Unlock()
	if !shouldRefresh {
		return old.Value, nil
	}
	ch := m.group.DoChan(credential, func() (any, error) {
		m.mu.Lock()
		latest := m.tokens[credential]
		now := m.now()
		m.mu.Unlock()
		if latest.Value != "" && now.Before(latest.refreshAt) {
			return latest.Value, nil
		}
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		token, err := fetch(bounded)
		if err != nil {
			return "", err
		}
		now = m.now()
		if token.Value == "" || !token.Expiry.After(now) {
			return "", errors.New("provider returned an expired token")
		}
		m.mu.Lock()
		for k, v := range m.tokens {
			if !now.Before(v.Expiry) {
				delete(m.tokens, k)
			}
		}
		m.tokens[credential] = cachedToken{
			Token:     token,
			refreshAt: token.Expiry.Add(-token.Expiry.Sub(now) / 10),
		}
		m.mu.Unlock()
		return token.Value, nil
	})
	if valid {
		return old.Value, nil
	}
	select {
	case res := <-ch:
		if res.Err != nil {
			return "", res.Err
		}
		return res.Val.(string), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
