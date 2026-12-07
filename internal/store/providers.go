package store

import (
	"context"
	"database/sql"
)

func (s *Store) ListProviders(ctx context.Context) ([]Provider, error) {
	rows, err := s.db.QueryContext(ctx, `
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

func (s *Store) ListKeys(ctx context.Context, providerID string) ([]ProviderKey, error) {
	query := `SELECT id, provider_id, label, secret_ciphertext, fingerprint, weight, priority, enabled, created_at, updated_at FROM provider_keys`
	var args []any
	if providerID != "" {
		query += ` WHERE provider_id = ?`
		args = append(args, providerID)
	}
	query += ` ORDER BY priority ASC, created_at ASC, id ASC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []ProviderKey{}
	for rows.Next() {
		var k ProviderKey
		if err := rows.Scan(&k.ID, &k.ProviderID, &k.Label, &k.SecretCiphertext, &k.Fingerprint, &k.Weight, &k.Priority, &k.Enabled, &k.CreatedAt, &k.UpdatedAt); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, k)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) AddKey(ctx context.Context, k ProviderKey) error {
	if k.Weight <= 0 {
		k.Weight = 100
	}
	if k.Label == "" {
		k.Label = "默认密钥"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO provider_keys (id, provider_id, label, secret_ciphertext, fingerprint, weight, priority, enabled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.ProviderID, k.Label, k.SecretCiphertext, k.Fingerprint, k.Weight, k.Priority, k.Enabled)
	return mapErr(err)
}

func (s *Store) UpdateKey(ctx context.Context, k ProviderKey) error {
	if k.Weight <= 0 {
		k.Weight = 100
	}
	var res sql.Result
	var err error
	if k.SecretCiphertext != "" {
		res, err = s.db.ExecContext(ctx, `
			UPDATE provider_keys
			SET label = ?, secret_ciphertext = ?, fingerprint = ?, weight = ?, priority = ?, enabled = ?, updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND provider_id = ?`,
			k.Label, k.SecretCiphertext, k.Fingerprint, k.Weight, k.Priority, k.Enabled, k.ID, k.ProviderID)
	} else {
		res, err = s.db.ExecContext(ctx, `
			UPDATE provider_keys
			SET label = ?, weight = ?, priority = ?, enabled = ?, updated_at = CURRENT_TIMESTAMP
			WHERE id = ? AND provider_id = ?`,
			k.Label, k.Weight, k.Priority, k.Enabled, k.ID, k.ProviderID)
	}
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteKey(ctx context.Context, providerID, keyID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM provider_keys WHERE id = ? AND provider_id = ?`, keyID, providerID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListModelConfigs(ctx context.Context, providerID string) ([]ModelConfig, error) {
	query := `SELECT provider_id, model_id, is_custom, operation, display_name, public_id, enabled, default_voice, voice_policy, enabled_voices, custom_voices, default_extra, updated_at FROM model_configs`
	var args []any
	if providerID != "" {
		query += ` WHERE provider_id = ?`
		args = append(args, providerID)
	}
	query += ` ORDER BY provider_id ASC, model_id ASC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []ModelConfig{}
	for rows.Next() {
		var m ModelConfig
		var evRaw, cvRaw, exRaw string
		if err := rows.Scan(&m.ProviderID, &m.ModelID, &m.IsCustom, &m.Operation, &m.DisplayName, &m.PublicID, &m.Enabled, &m.DefaultVoice, &m.VoicePolicy, &evRaw, &cvRaw, &exRaw, &m.UpdatedAt); err != nil {
			return nil, mapErr(err)
		}
		m.EnabledVoices = unmarshalJSON(evRaw, []string{})
		m.CustomVoices = unmarshalJSON(cvRaw, []CustomVoice{})
		m.DefaultExtra = unmarshalJSON(exRaw, map[string]any{})
		out = append(out, m)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) GetModelConfig(ctx context.Context, providerID, modelID string) (ModelConfig, error) {
	var m ModelConfig
	var evRaw, cvRaw, exRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT provider_id, model_id, is_custom, operation, display_name, public_id, enabled, default_voice, voice_policy, enabled_voices, custom_voices, default_extra, updated_at
		FROM model_configs WHERE provider_id = ? AND model_id = ?`, providerID, modelID).
		Scan(&m.ProviderID, &m.ModelID, &m.IsCustom, &m.Operation, &m.DisplayName, &m.PublicID, &m.Enabled, &m.DefaultVoice, &m.VoicePolicy, &evRaw, &cvRaw, &exRaw, &m.UpdatedAt)
	if err != nil {
		return m, mapErr(err)
	}
	m.EnabledVoices = unmarshalJSON(evRaw, []string{})
	m.CustomVoices = unmarshalJSON(cvRaw, []CustomVoice{})
	m.DefaultExtra = unmarshalJSON(exRaw, map[string]any{})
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
		INSERT INTO model_configs (provider_id, model_id, is_custom, operation, display_name, public_id, enabled, default_voice, voice_policy, enabled_voices, custom_voices, default_extra, updated_at)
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
			default_extra = excluded.default_extra,
			updated_at = CURRENT_TIMESTAMP`,
		m.ProviderID, m.ModelID, m.IsCustom, m.Operation, m.DisplayName, m.PublicID, m.Enabled,
		m.DefaultVoice, m.VoicePolicy,
		marshalJSON(m.EnabledVoices, "[]"),
		marshalJSON(m.CustomVoices, "[]"),
		marshalJSON(m.DefaultExtra, "{}"))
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

func (s *Store) ListFallbackAliases(ctx context.Context) ([]FallbackAlias, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, type, strategy, on_unsupported_param, targets, enabled, updated_at
		FROM fallback_aliases ORDER BY id ASC`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []FallbackAlias{}
	for rows.Next() {
		var a FallbackAlias
		var targetsRaw string
		if err := rows.Scan(&a.ID, &a.Type, &a.Strategy, &a.OnUnsupportedParam, &targetsRaw, &a.Enabled, &a.UpdatedAt); err != nil {
			return nil, mapErr(err)
		}
		a.Targets = unmarshalJSON(targetsRaw, []FallbackTarget{})
		out = append(out, a)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) UpsertFallbackAlias(ctx context.Context, a FallbackAlias) error {
	if a.Strategy == "" {
		a.Strategy = "failover"
	}
	if a.OnUnsupportedParam == "" {
		a.OnUnsupportedParam = "ignore"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO fallback_aliases (id, type, strategy, on_unsupported_param, targets, enabled, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(id) DO UPDATE SET
			type = excluded.type,
			strategy = excluded.strategy,
			on_unsupported_param = excluded.on_unsupported_param,
			targets = excluded.targets,
			enabled = excluded.enabled,
			updated_at = CURRENT_TIMESTAMP`,
		a.ID, a.Type, a.Strategy, a.OnUnsupportedParam, marshalJSON(a.Targets, "[]"), a.Enabled)
	return mapErr(err)
}

func (s *Store) DeleteFallbackAlias(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM fallback_aliases WHERE id = ?`, id)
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
	var err error
	if data.Providers, err = s.ListProviders(ctx); err != nil {
		return data, err
	}
	if data.Keys, err = s.ListKeys(ctx, ""); err != nil {
		return data, err
	}
	if data.Models, err = s.ListModelConfigs(ctx, ""); err != nil {
		return data, err
	}
	if data.Aliases, err = s.ListFallbackAliases(ctx); err != nil {
		return data, err
	}
	if data.APIKeys, err = s.ListAPIKeys(ctx); err != nil {
		return data, err
	}
	return data, nil
}
