package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"dolphin/internal/driver"
	"dolphin/internal/httpx"
	"dolphin/internal/runtime"
	"dolphin/internal/secure"
	"dolphin/internal/store"
)

type accountView struct {
	store.Account
	Config            map[string]any               `json:"config"`
	ConfiguredSecrets []string                     `json:"configured_secrets"`
	Runtime           runtime.AccountRuntimeStatus `json:"runtime"`
}

func (a *App) viewAccount(k store.Account, values map[string]any, m driver.Manifest) accountView {
	out := accountView{
		Account:           k,
		Config:            map[string]any{},
		ConfiguredSecrets: []string{},
		Runtime:           a.Scheduler.AccountStatus(k.ID),
	}
	for _, f := range m.ConfigSchema {
		v, ok := values[f.Key]
		if !ok || f.Scope != "account" {
			continue
		}
		if f.Secret {
			out.ConfiguredSecrets = append(out.ConfiguredSecrets, f.Key)
		} else {
			out.Config[f.Key] = v
		}
	}
	return out
}

func validateFields(m driver.Manifest, scope string, values map[string]any) error {
	fields := map[string]bool{}
	for _, f := range m.ConfigSchema {
		if f.Scope != scope {
			continue
		}
		if scope == "provider" && f.Secret {
			return httpx.Invalid("敏感字段必须属于账号")
		}
		fields[f.Key] = true
		if f.Required && f.Default == "" && (values[f.Key] == nil || values[f.Key] == "") {
			return httpx.Invalid("请填写 " + f.Label)
		}
	}
	for k := range values {
		if !fields[k] {
			return httpx.Invalid("配置字段不属于 " + scope + ": " + k)
		}
	}
	return nil
}

func (a *App) getAccount(r *http.Request) (store.Account, error) {
	acct, err := a.Store.GetAccount(r.Context(), chi.URLParam(r, "id"), chi.URLParam(r, "account_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Account{}, httpx.Missing()
		}
		return store.Account{}, err
	}
	return acct, nil
}

func (a *App) handleSaveAccount(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	p, drv, err := a.loadProviderWithDriver(ctx, chi.URLParam(r, "id"))
	if err != nil {
		return err
	}
	m := drv.Manifest()
	acct := store.Account{ProviderID: p.ID, AccountSettings: store.AccountSettings{Priority: 1, Enabled: true}}
	values := map[string]any{}
	if r.Method == http.MethodPatch {
		acct, err = a.getAccount(r)
		if err != nil {
			return err
		}
		values, err = a.Runtime.AccountConfig(acct)
		if err != nil {
			return err
		}
	}
	in := struct {
		store.AccountSettings
		Config map[string]any `json:"config"`
	}{acct.AccountSettings, values}
	// JSON objects merge into the existing map. Explicit null clears a field.
	if err := decodeStrictJSON(w, r, &in); err != nil {
		return err
	}
	acct.AccountSettings = in.AccountSettings
	acct.Name = strings.TrimSpace(in.Name)
	if acct.Name == "" {
		return httpx.Invalid("请填写账号名称")
	}
	if in.Priority < 0 || in.MaxConcurrent < 0 || in.RPMLimit < 0 {
		return httpx.Invalid("优先级和限额不能为负数")
	}

	if in.Config == nil {
		return httpx.Invalid("config 必须是对象")
	}
	for k, v := range in.Config {
		if str, ok := v.(string); ok {
			v = strings.TrimSpace(str)
			in.Config[k] = v
		}
		if v == nil || v == "" {
			delete(in.Config, k)
		}
	}
	if err := validateFields(m, "account", in.Config); err != nil {
		return err
	}
	if !m.OptionalAuth {
		hasSecret := false
		for _, f := range m.ConfigSchema {
			if f.Secret && in.Config[f.Key] != nil {
				hasSecret = true
			}
		}
		if !hasSecret {
			return httpx.Invalid("请填写账号凭据")
		}
	}
	status, action, save := 200, "update", a.Store.UpdateAccount
	if r.Method == http.MethodPost {
		acct.ID = secure.Random("acct_")
		status, action, save = 201, "create", a.Store.AddAccount
	}
	raw, err := json.Marshal(in.Config)
	if err != nil {
		return err
	}
	acct.SecretCiphertext = a.Keys.Seal(acct.ID, string(raw))
	acct.Fingerprint = secretFingerprint(string(raw))
	if err := save(ctx, acct); err != nil {
		return err
	}
	a.Scheduler.ClearAccountCooldown(acct.ID)
	if err := a.Runtime.Rebuild(ctx); err != nil {
		return err
	}
	a.audit(ctx, adminUser(ctx), action, "account", acct.ID, map[string]any{"provider_id": p.ID, "name": acct.Name})
	return httpx.JSON(w, status, a.viewAccount(acct, in.Config, m))
}
