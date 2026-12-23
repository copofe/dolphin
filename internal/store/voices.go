package store

import (
	"context"
	"strings"
)

func (s *Store) ListVoices(ctx context.Context, providerID, modelID string) ([]ManagedVoice, error) {
	return listVoices(ctx, s.db, providerID, modelID)
}

func listVoices(ctx context.Context, q queryer, providerID, modelID string) ([]ManagedVoice, error) {
	query := `
		SELECT id, provider_id, account_id, model_id, voice_id, name, source, status, status_message,
		       creator_api_key_id, languages, prompt, preview_text, preview_format, preview_url, metadata,
		       created_at, updated_at
		FROM voices`
	var conds []string
	var args []any
	if providerID != "" {
		conds = append(conds, `provider_id = ?`)
		args = append(args, providerID)
	}
	if modelID != "" {
		conds = append(conds, `(model_id = ? OR model_id = '')`)
		args = append(args, modelID)
	}
	if len(conds) > 0 {
		query += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	query += ` ORDER BY created_at DESC, id DESC`

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []ManagedVoice{}
	for rows.Next() {
		v, err := scanManagedVoice(rows)
		if err != nil {
			return nil, mapErr(err)
		}
		out = append(out, v)
	}
	return out, mapErr(rows.Err())
}

type voiceScanner interface {
	Scan(dest ...any) error
}

func scanManagedVoice(sc voiceScanner) (ManagedVoice, error) {
	var v ManagedVoice
	var langsRaw, metaRaw string
	err := sc.Scan(
		&v.ID, &v.ProviderID, &v.AccountID, &v.ModelID, &v.VoiceID, &v.Name,
		&v.Source, &v.Status, &v.StatusMessage, &v.CreatorAPIKeyID,
		&langsRaw, &v.Prompt, &v.PreviewText, &v.PreviewFormat, &v.PreviewURL, &metaRaw,
		&v.CreatedAt, &v.UpdatedAt,
	)
	if err != nil {
		return v, err
	}
	v.Languages = unmarshalJSON(langsRaw, []string{})
	v.Metadata = unmarshalJSON(metaRaw, map[string]any{})
	return v, nil
}

// GetVoice looks up a managed voice by provider + model + upstream voice_id, preferring an exact model_id match
// and falling back to a provider-wide (model_id = ”) voice if present.
func (s *Store) GetVoice(ctx context.Context, providerID, modelID, voiceID string) (ManagedVoice, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, provider_id, account_id, model_id, voice_id, name, source, status, status_message,
		       creator_api_key_id, languages, prompt, preview_text, preview_format, preview_url, metadata,
		       created_at, updated_at
		FROM voices
		WHERE provider_id = ? AND voice_id = ? AND (model_id = ? OR model_id = '')
		ORDER BY CASE WHEN model_id = ? THEN 0 ELSE 1 END
		LIMIT 1`, providerID, voiceID, modelID, modelID)
	v, err := scanManagedVoice(row)
	return v, mapErr(err)
}

func (s *Store) UpsertVoice(ctx context.Context, v ManagedVoice) (ManagedVoice, error) {
	if v.Status == "" {
		v.Status = "ready"
	}
	if v.Name == "" {
		v.Name = v.VoiceID
	}
	if v.Languages == nil {
		v.Languages = []string{}
	}
	if v.Metadata == nil {
		v.Metadata = map[string]any{}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO voices (
			id, provider_id, account_id, model_id, voice_id, name, source, status, status_message,
			creator_api_key_id, languages, prompt, preview_text, preview_format, preview_url, metadata, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(provider_id, model_id, voice_id) DO UPDATE SET
			account_id = excluded.account_id,
			name = excluded.name,
			source = excluded.source,
			status = excluded.status,
			status_message = excluded.status_message,
			creator_api_key_id = excluded.creator_api_key_id,
			languages = excluded.languages,
			prompt = excluded.prompt,
			preview_text = excluded.preview_text,
			preview_format = excluded.preview_format,
			preview_url = excluded.preview_url,
			metadata = excluded.metadata,
			updated_at = CURRENT_TIMESTAMP`,
		v.ID, v.ProviderID, v.AccountID, v.ModelID, v.VoiceID, v.Name, v.Source, v.Status, v.StatusMessage,
		v.CreatorAPIKeyID, marshalJSON(v.Languages, "[]"), v.Prompt, v.PreviewText, v.PreviewFormat, v.PreviewURL,
		marshalJSON(v.Metadata, "{}"),
	)
	if err != nil {
		return v, mapErr(err)
	}
	return s.GetVoice(ctx, v.ProviderID, v.ModelID, v.VoiceID)
}

func (s *Store) UpdateVoiceStatus(ctx context.Context, id, status, statusMessage, previewURL string, metadata map[string]any) error {
	if metadata == nil {
		metadata = map[string]any{}
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE voices
		SET status = ?,
		    status_message = ?,
		    preview_url = CASE WHEN ? != '' THEN ? ELSE preview_url END,
		    metadata = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		status, statusMessage, previewURL, previewURL, marshalJSON(metadata, "{}"), id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteVoice(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM voices WHERE id = ?`, id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CountVoicesByCreator(ctx context.Context, creatorAPIKeyID string) (int, error) {
	if creatorAPIKeyID == "" {
		return 0, nil
	}
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM voices WHERE creator_api_key_id = ? AND status != 'failed'`, creatorAPIKeyID).Scan(&count)
	return count, mapErr(err)
}
