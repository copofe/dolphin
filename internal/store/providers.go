package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

func (s *Store) ListProviders(ctx context.Context) ([]Provider, error) {
	return listProviders(ctx, s.db)
}

func listProviders(ctx context.Context, q queryer) ([]Provider, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, driver_id, name, enabled, region, base_url, settings, created_at, updated_at
		FROM providers ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		var p Provider
		var settingsRaw string
		if err := rows.Scan(&p.ID, &p.DriverID, &p.Name, &p.Enabled, &p.Region, &p.BaseURL, &settingsRaw, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, mapErr(err)
		}
		p.Settings = unmarshalJSON(settingsRaw, map[string]any{})
		out = append(out, p)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) GetProvider(ctx context.Context, id string) (Provider, error) {
	var p Provider
	var settingsRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, driver_id, name, enabled, region, base_url, settings, created_at, updated_at
		FROM providers WHERE id = ?`, id).
		Scan(&p.ID, &p.DriverID, &p.Name, &p.Enabled, &p.Region, &p.BaseURL, &settingsRaw, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return p, mapErr(err)
	}
	p.Settings = unmarshalJSON(settingsRaw, map[string]any{})
	return p, nil
}

func (s *Store) UpsertProvider(ctx context.Context, p Provider) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO providers (id, driver_id, name, enabled, region, base_url, settings, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			driver_id = excluded.driver_id,
			name = excluded.name,
			enabled = excluded.enabled,
			region = excluded.region,
			base_url = excluded.base_url,
			settings = excluded.settings,
			updated_at = CURRENT_TIMESTAMP`,
		p.ID, p.DriverID, p.Name, p.Enabled, p.Region, p.BaseURL, marshalJSON(p.Settings, "{}"))
	return mapErr(err)
}

func (s *Store) DeleteProvider(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM providers WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListAccounts(ctx context.Context, providerID string) ([]Account, error) {
	return listAccounts(ctx, s.db, providerID)
}

func listAccounts(ctx context.Context, q queryer, providerID string) ([]Account, error) {
	query := `SELECT id, provider_id, name, secret_ciphertext, fingerprint, priority, max_concurrent, rpm_limit, enabled, created_at, updated_at FROM provider_accounts`
	var args []any
	if providerID != "" {
		query += ` WHERE provider_id = ?`
		args = append(args, providerID)
	}
	query += ` ORDER BY priority ASC, created_at ASC, id ASC`
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var k Account
		if err := rows.Scan(&k.ID, &k.ProviderID, &k.Name, &k.SecretCiphertext, &k.Fingerprint, &k.Priority, &k.MaxConcurrent, &k.RPMLimit, &k.Enabled, &k.CreatedAt, &k.UpdatedAt); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, k)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) GetAccount(ctx context.Context, providerID, accountID string) (Account, error) {
	var k Account
	err := s.db.QueryRowContext(ctx, `
		SELECT id, provider_id, name, secret_ciphertext, fingerprint, priority, max_concurrent, rpm_limit, enabled, created_at, updated_at
		FROM provider_accounts WHERE provider_id = ? AND id = ?`, providerID, accountID).
		Scan(&k.ID, &k.ProviderID, &k.Name, &k.SecretCiphertext, &k.Fingerprint, &k.Priority, &k.MaxConcurrent, &k.RPMLimit, &k.Enabled, &k.CreatedAt, &k.UpdatedAt)
	return k, mapErr(err)
}

func (s *Store) AddAccount(ctx context.Context, k Account) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO provider_accounts (id, provider_id, name, secret_ciphertext, fingerprint, priority, max_concurrent, rpm_limit, enabled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.ProviderID, k.Name, k.SecretCiphertext, k.Fingerprint, k.Priority, k.MaxConcurrent, k.RPMLimit, k.Enabled)
	return mapErr(err)
}

func (s *Store) UpdateAccount(ctx context.Context, k Account) error {
	res, err := s.db.ExecContext(ctx, `UPDATE provider_accounts
 SET name=?,secret_ciphertext=?,fingerprint=?,priority=?,max_concurrent=?,rpm_limit=?,enabled=?,updated_at=CURRENT_TIMESTAMP
 WHERE id=? AND provider_id=?`, k.Name, k.SecretCiphertext, k.Fingerprint, k.Priority, k.MaxConcurrent, k.RPMLimit, k.Enabled, k.ID, k.ProviderID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAccount(ctx context.Context, providerID, keyID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM provider_accounts WHERE id = ? AND provider_id = ?`, keyID, providerID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func unmarshalSpecOverride(raw string) *ModelSpecOverride {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil
	}
	var spec ModelSpecOverride
	if err := json.Unmarshal([]byte(trimmed), &spec); err != nil {
		return nil
	}
	return &spec
}

func (s *Store) ListModelConfigs(ctx context.Context, providerID string) ([]ModelConfig, error) {
	return listModelConfigs(ctx, s.db, providerID)
}

func listModelConfigs(ctx context.Context, q queryer, providerID string) ([]ModelConfig, error) {
	query := `SELECT provider_id, model_id, is_custom, operation, display_name, public_id, enabled, default_voice, voice_policy, enabled_voices, custom_voices, spec, updated_at FROM model_configs`
	var args []any
	if providerID != "" {
		query += ` WHERE provider_id = ?`
		args = append(args, providerID)
	}
	query += ` ORDER BY provider_id ASC, model_id ASC`
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []ModelConfig{}
	for rows.Next() {
		var m ModelConfig
		var evRaw, cvRaw, specRaw string
		if err := rows.Scan(&m.ProviderID, &m.ModelID, &m.IsCustom, &m.Operation, &m.DisplayName, &m.PublicID, &m.Enabled, &m.DefaultVoice, &m.VoicePolicy, &evRaw, &cvRaw, &specRaw, &m.UpdatedAt); err != nil {
			return nil, mapErr(err)
		}
		m.EnabledVoices = unmarshalJSON(evRaw, []string{})
		m.CustomVoices = unmarshalJSON(cvRaw, []CustomVoice{})
		m.Spec = unmarshalSpecOverride(specRaw)
		out = append(out, m)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) GetModelConfig(ctx context.Context, providerID, modelID string) (ModelConfig, error) {
	var m ModelConfig
	var evRaw, cvRaw, specRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT provider_id, model_id, is_custom, operation, display_name, public_id, enabled, default_voice, voice_policy, enabled_voices, custom_voices, spec, updated_at
		FROM model_configs WHERE provider_id = ? AND model_id = ?`, providerID, modelID).
		Scan(&m.ProviderID, &m.ModelID, &m.IsCustom, &m.Operation, &m.DisplayName, &m.PublicID, &m.Enabled, &m.DefaultVoice, &m.VoicePolicy, &evRaw, &cvRaw, &specRaw, &m.UpdatedAt)
	if err != nil {
		return m, mapErr(err)
	}
	m.EnabledVoices = unmarshalJSON(evRaw, []string{})
	m.CustomVoices = unmarshalJSON(cvRaw, []CustomVoice{})
	m.Spec = unmarshalSpecOverride(specRaw)
	return m, nil
}

func (s *Store) UpsertModelConfig(ctx context.Context, m ModelConfig) error {
	if m.VoicePolicy == "" {
		m.VoicePolicy = "selected"
	}
	if m.PublicID == "" {
		m.PublicID = m.ProviderID + "/" + m.ModelID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO model_configs (provider_id, model_id, is_custom, operation, display_name, public_id, enabled, default_voice, voice_policy, enabled_voices, custom_voices, spec, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(provider_id, model_id) DO UPDATE SET
			is_custom = excluded.is_custom,
			operation = excluded.operation,
			display_name = excluded.display_name,
			public_id = excluded.public_id,
			enabled = excluded.enabled,
			default_voice = excluded.default_voice,
			voice_policy = excluded.voice_policy,
			enabled_voices = excluded.enabled_voices,
			custom_voices = excluded.custom_voices,
			spec = excluded.spec,
			updated_at = CURRENT_TIMESTAMP`,
		m.ProviderID, m.ModelID, m.IsCustom, m.Operation, m.DisplayName, m.PublicID, m.Enabled,
		m.DefaultVoice, m.VoicePolicy,
		marshalJSON(m.EnabledVoices, "[]"),
		marshalJSON(m.CustomVoices, "[]"),
		marshalJSON(m.Spec, "{}"))
	return mapErr(err)
}

func (s *Store) DeleteModelConfig(ctx context.Context, providerID, modelID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM model_configs WHERE provider_id = ? AND model_id = ?`, providerID, modelID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListPlugins(ctx context.Context) ([]PluginRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, source, transport, enabled, priority, endpoint, token_ciphertext, timeout_ms, fail_policy, options, created_at, updated_at
		FROM plugins ORDER BY priority ASC, created_at ASC, id ASC`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []PluginRecord{}
	for rows.Next() {
		var p PluginRecord
		var optsRaw string
		if err := rows.Scan(
			&p.ID, &p.Source, &p.Transport, &p.Enabled, &p.Priority,
			&p.Endpoint, &p.TokenCiphertext, &p.TimeoutMS, &p.FailPolicy, &optsRaw,
			&p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, mapErr(err)
		}
		p.Options = unmarshalJSON(optsRaw, map[string]any{})
		out = append(out, p)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) GetPlugin(ctx context.Context, id string) (PluginRecord, error) {
	var p PluginRecord
	var optsRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, source, transport, enabled, priority, endpoint, token_ciphertext, timeout_ms, fail_policy, options, created_at, updated_at
		FROM plugins WHERE id = ?`, id).Scan(
		&p.ID, &p.Source, &p.Transport, &p.Enabled, &p.Priority,
		&p.Endpoint, &p.TokenCiphertext, &p.TimeoutMS, &p.FailPolicy, &optsRaw,
		&p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return p, mapErr(err)
	}
	p.Options = unmarshalJSON(optsRaw, map[string]any{})
	return p, nil
}

func (s *Store) UpsertPlugin(ctx context.Context, p PluginRecord) error {
	if p.Source == "" {
		p.Source = "ui"
	}
	if p.Transport == "" {
		p.Transport = "remote"
	}
	if p.Priority < 0 {
		p.Priority = 100
	}
	if p.TimeoutMS <= 0 {
		p.TimeoutMS = 30000
	}
	if p.FailPolicy == "" {
		p.FailPolicy = "open"
	}
	if p.Options == nil {
		p.Options = map[string]any{}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO plugins (id, source, transport, enabled, priority, endpoint, token_ciphertext, timeout_ms, fail_policy, options, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			source = excluded.source,
			transport = excluded.transport,
			enabled = excluded.enabled,
			priority = excluded.priority,
			endpoint = excluded.endpoint,
			token_ciphertext = excluded.token_ciphertext,
			timeout_ms = excluded.timeout_ms,
			fail_policy = excluded.fail_policy,
			options = excluded.options,
			updated_at = CURRENT_TIMESTAMP`,
		p.ID, p.Source, p.Transport, p.Enabled, p.Priority,
		p.Endpoint, p.TokenCiphertext, p.TimeoutMS, p.FailPolicy, marshalJSON(p.Options, "{}"),
	)
	return mapErr(err)
}

func (s *Store) DeletePlugin(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM plugins WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListRoutes(ctx context.Context) ([]Route, error) {
	return listRoutes(ctx, s.db)
}

func listRoutes(ctx context.Context, q queryer) ([]Route, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, type, description, strategy, pinned_target, on_unsupported_param, targets, rules, enabled, updated_at
		FROM routes ORDER BY id ASC`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []Route{}
	for rows.Next() {
		var rt Route
		var targetsRaw, rulesRaw string
		if err := rows.Scan(&rt.ID, &rt.Type, &rt.Description, &rt.Strategy, &rt.PinnedTarget, &rt.OnUnsupportedParam, &targetsRaw, &rulesRaw, &rt.Enabled, &rt.UpdatedAt); err != nil {
			return nil, mapErr(err)
		}
		rt.Targets = unmarshalJSON(targetsRaw, []RouteTarget{})
		rt.Rules = unmarshalJSON(rulesRaw, []RouteRule{})
		out = append(out, rt)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) GetRoute(ctx context.Context, id string) (Route, error) {
	var rt Route
	var targetsRaw, rulesRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, type, description, strategy, pinned_target, on_unsupported_param, targets, rules, enabled, updated_at
		FROM routes WHERE id = ?`, id).Scan(
		&rt.ID, &rt.Type, &rt.Description, &rt.Strategy, &rt.PinnedTarget, &rt.OnUnsupportedParam, &targetsRaw, &rulesRaw, &rt.Enabled, &rt.UpdatedAt,
	)
	if err != nil {
		return rt, mapErr(err)
	}
	rt.Targets = unmarshalJSON(targetsRaw, []RouteTarget{})
	rt.Rules = unmarshalJSON(rulesRaw, []RouteRule{})
	return rt, nil
}

func (s *Store) UpsertRoute(ctx context.Context, rt Route) error {
	if rt.Strategy == "" {
		rt.Strategy = "failover"
	}
	if rt.OnUnsupportedParam == "" {
		rt.OnUnsupportedParam = "ignore"
	}
	if rt.Targets == nil {
		rt.Targets = []RouteTarget{}
	}
	if rt.Rules == nil {
		rt.Rules = []RouteRule{}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO routes (id, type, description, strategy, pinned_target, on_unsupported_param, targets, rules, enabled, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			type = excluded.type,
			description = excluded.description,
			strategy = excluded.strategy,
			pinned_target = excluded.pinned_target,
			on_unsupported_param = excluded.on_unsupported_param,
			targets = excluded.targets,
			rules = excluded.rules,
			enabled = excluded.enabled,
			updated_at = CURRENT_TIMESTAMP`,
		rt.ID, rt.Type, rt.Description, rt.Strategy, rt.PinnedTarget, rt.OnUnsupportedParam,
		marshalJSON(rt.Targets, "[]"), marshalJSON(rt.Rules, "[]"), rt.Enabled)
	return mapErr(err)
}

func (s *Store) SetRoutePin(ctx context.Context, id, pinnedTarget string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE routes SET pinned_target = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, pinnedTarget, id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteRoute(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM routes WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) LoadSnapshotData(ctx context.Context) (SnapshotData, error) {
	var data SnapshotData
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return data, mapErr(err)
	}
	defer tx.Rollback()

	if data.Providers, err = listProviders(ctx, tx); err != nil {
		return data, err
	}
	if data.Accounts, err = listAccounts(ctx, tx, ""); err != nil {
		return data, err
	}
	if data.Models, err = listModelConfigs(ctx, tx, ""); err != nil {
		return data, err
	}
	if data.Voices, err = listVoices(ctx, tx, "", ""); err != nil {
		return data, err
	}
	if data.Routes, err = listRoutes(ctx, tx); err != nil {
		return data, err
	}
	if data.APIKeys, err = listAPIKeys(ctx, tx); err != nil {
		return data, err
	}
	return data, nil
}
