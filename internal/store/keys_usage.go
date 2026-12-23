package store

import (
	"context"
	"database/sql"
	"time"
)

func (s *Store) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	return listAPIKeys(ctx, s.db)
}

func scanAPIKey(sc interface{ Scan(...any) error }) (APIKey, error) {
	var k APIKey
	var scopesRaw, allowedRaw string
	var expires, lastUsed sql.NullTime
	if err := sc.Scan(&k.ID, &k.Name, &k.KeyHash, &k.KeyPrefix, &k.KeyCiphertext, &scopesRaw, &allowedRaw, &k.MaxVoices, &k.MaxConcurrent, &k.RPMLimit, &k.DailyCharLimit, &k.DailyAudioMSLimit, &k.Status, &expires, &lastUsed, &k.CreatedAt); err != nil {
		return k, err
	}
	k.HasSecret = k.KeyCiphertext != ""
	k.Scopes = unmarshalJSON(scopesRaw, []string{"tts", "asr"})
	k.AllowedModels = unmarshalJSON(allowedRaw, []string{})
	if expires.Valid {
		t := expires.Time.UTC()
		k.ExpiresAt = &t
	}
	if lastUsed.Valid {
		t := lastUsed.Time.UTC()
		k.LastUsedAt = &t
	}
	return k, nil
}

func listAPIKeys(ctx context.Context, q queryer) ([]APIKey, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, name, key_hash, key_prefix, key_ciphertext, scopes, allowed_models, max_voices, max_concurrent, rpm_limit, daily_char_limit, daily_audio_ms_limit, status, expires_at, last_used_at, created_at
		FROM api_keys ORDER BY created_at DESC, id ASC`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, mapErr(err)
		}
		out = append(out, k)
	}
	return out, mapErr(rows.Err())
}

func (s *Store) GetAPIKey(ctx context.Context, id string) (APIKey, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, key_hash, key_prefix, key_ciphertext, scopes, allowed_models, max_voices, max_concurrent, rpm_limit, daily_char_limit, daily_audio_ms_limit, status, expires_at, last_used_at, created_at
		FROM api_keys WHERE id = ?`, id)
	k, err := scanAPIKey(row)
	return k, mapErr(err)
}

func (s *Store) CreateAPIKey(ctx context.Context, k APIKey) error {
	if k.Status == "" {
		k.Status = "active"
	}
	if len(k.Scopes) == 0 {
		k.Scopes = []string{"tts", "asr"}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO api_keys (id, name, key_hash, key_prefix, key_ciphertext, scopes, allowed_models, max_voices, max_concurrent, rpm_limit, daily_char_limit, daily_audio_ms_limit, status, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.Name, k.KeyHash, k.KeyPrefix, k.KeyCiphertext,
		marshalJSON(k.Scopes, `["tts","asr"]`), marshalJSON(k.AllowedModels, "[]"),
		k.MaxVoices, k.MaxConcurrent, k.RPMLimit, k.DailyCharLimit, k.DailyAudioMSLimit, k.Status, k.ExpiresAt)
	return mapErr(err)
}

func (s *Store) UpdateAPIKey(ctx context.Context, id string, name string, scopes, allowedModels []string, maxVoices, maxConcurrent, rpm, dailyChars, dailyAudioMS int, status string) error {
	if len(scopes) == 0 {
		scopes = []string{"tts", "asr"}
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE api_keys
		SET name = ?, scopes = ?, allowed_models = ?, max_voices = ?, max_concurrent = ?, rpm_limit = ?, daily_char_limit = ?, daily_audio_ms_limit = ?, status = ?
		WHERE id = ?`,
		name, marshalJSON(scopes, `["tts","asr"]`), marshalJSON(allowedModels, "[]"), maxVoices, maxConcurrent, rpm, dailyChars, dailyAudioMS, status, id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAPIKey(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchAPIKeys(ctx context.Context, lastUsed map[string]time.Time) error {
	if len(lastUsed) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback()
	for id, at := range lastUsed {
		if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, at.UTC(), id); err != nil {
			return mapErr(err)
		}
	}
	return mapErr(tx.Commit())
}

func (s *Store) RecordUsageBatch(ctx context.Context, events []UsageEvent) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO usage_events (request_id, api_key_id, provider_id, model_public_id, route_id, route_attempts, operation, mode, status_code, ttfa_ms, duration_ms, chars, audio_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return mapErr(err)
	}
	defer stmt.Close()
	for _, e := range events {
		at := e.CreatedAt
		if at.IsZero() {
			at = time.Now().UTC()
		}
		attempts := e.RouteAttempts
		if attempts <= 0 {
			attempts = 1
		}
		if _, err := stmt.ExecContext(ctx, e.RequestID, e.APIKeyID, e.ProviderID, e.ModelPublicID, e.RouteID, attempts, e.Operation, e.Mode, e.StatusCode, e.TTFAMs, e.DurationMS, e.Chars, e.AudioMS, at.UTC()); err != nil {
			return mapErr(err)
		}
	}
	return mapErr(tx.Commit())
}

func (s *Store) QueryUsageOverview(ctx context.Context, windowHours int) (UsageOverview, error) {
	if windowHours <= 0 {
		windowHours = 24
	}
	out := UsageOverview{
		WindowHours: windowHours,
		ByModel:     []UsageModelStats{},
		Recent:      []UsageEvent{},
	}
	since := time.Now().UTC().Add(-time.Duration(windowHours) * time.Hour)

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, mapErr(err)
	}
	defer tx.Rollback()

	var avg sql.NullFloat64
	err = tx.QueryRowContext(ctx, `
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN status_code >= 400 THEN 1 ELSE 0 END), 0),
		       AVG(CASE WHEN ttfa_ms > 0 THEN ttfa_ms END),
		       COALESCE(SUM(chars), 0),
		       COALESCE(SUM(audio_ms), 0)
		FROM usage_events WHERE created_at >= ?`, since).
		Scan(&out.Requests, &out.Errors, &avg, &out.TotalChars, &out.TotalAudioMS)
	if err != nil {
		return out, mapErr(err)
	}
	if avg.Valid {
		out.AvgTTFAMs = avg.Float64
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT model_public_id, provider_id, operation,
		       COUNT(*),
		       COALESCE(SUM(CASE WHEN status_code >= 400 THEN 1 ELSE 0 END), 0),
		       COALESCE(AVG(CASE WHEN ttfa_ms > 0 THEN ttfa_ms END), 0),
		       COALESCE(SUM(chars), 0),
		       COALESCE(SUM(audio_ms), 0)
		FROM usage_events
		WHERE created_at >= ?
		GROUP BY model_public_id, provider_id, operation
		ORDER BY COUNT(*) DESC
		LIMIT 50`, since)
	if err != nil {
		return out, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var m UsageModelStats
		if err := rows.Scan(&m.ModelPublicID, &m.ProviderID, &m.Operation, &m.Requests, &m.Errors, &m.AvgTTFAMs, &m.TotalChars, &m.TotalAudioMS); err != nil {
			return out, mapErr(err)
		}
		out.ByModel = append(out.ByModel, m)
	}
	if err := rows.Err(); err != nil {
		return out, mapErr(err)
	}

	recentRows, err := tx.QueryContext(ctx, `
		SELECT id, request_id, api_key_id, provider_id, model_public_id, route_id, route_attempts, operation, mode, status_code, ttfa_ms, duration_ms, chars, audio_ms, created_at
		FROM usage_events WHERE created_at >= ? ORDER BY id DESC LIMIT 50`, since)
	if err != nil {
		return out, mapErr(err)
	}
	defer recentRows.Close()
	for recentRows.Next() {
		var e UsageEvent
		if err := recentRows.Scan(&e.ID, &e.RequestID, &e.APIKeyID, &e.ProviderID, &e.ModelPublicID, &e.RouteID, &e.RouteAttempts, &e.Operation, &e.Mode, &e.StatusCode, &e.TTFAMs, &e.DurationMS, &e.Chars, &e.AudioMS, &e.CreatedAt); err != nil {
			return out, mapErr(err)
		}
		out.Recent = append(out.Recent, e)
	}
	return out, mapErr(recentRows.Err())
}

func (s *Store) RecordAudit(ctx context.Context, actor, action, resourceType, resourceID string, detail map[string]any) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_logs (actor, action, resource_type, resource_id, detail)
		VALUES (?, ?, ?, ?, ?)`,
		actor, action, resourceType, resourceID, marshalJSON(detail, "{}"))
	return mapErr(err)
}

func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]AuditLog, error) {
	if limit <= 0 {
		limit = 50
	} else if limit > 500 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, actor, action, resource_type, resource_id, detail, created_at
		FROM audit_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []AuditLog{}
	for rows.Next() {
		var a AuditLog
		var detailRaw string
		if err := rows.Scan(&a.ID, &a.Actor, &a.Action, &a.ResourceType, &a.ResourceID, &detailRaw, &a.CreatedAt); err != nil {
			return nil, mapErr(err)
		}
		a.Detail = unmarshalJSON(detailRaw, map[string]any{})
		out = append(out, a)
	}
	return out, mapErr(rows.Err())
}
