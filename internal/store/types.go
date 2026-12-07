package store

import (
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("record not found")
	ErrConflict = errors.New("record conflict")
)

type Provider struct {
	ID        string         `json:"id"`
	DriverID  string         `json:"driver_id"`
	Name      string         `json:"name"`
	Enabled   bool           `json:"enabled"`
	Region    string         `json:"region"`
	BaseURL   string         `json:"base_url"`
	Settings  map[string]any `json:"settings"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type ProviderKey struct {
	ID               string    `json:"id"`
	ProviderID       string    `json:"provider_id"`
	Label            string    `json:"label"`
	SecretCiphertext string    `json:"-"`
	Fingerprint      string    `json:"fingerprint"`
	Weight           int       `json:"weight"`
	Priority         int       `json:"priority"`
	Enabled          bool      `json:"enabled"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type CustomVoice struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Languages []string `json:"languages,omitempty"`
	Gender    string   `json:"gender,omitempty"`
	Category  string   `json:"category,omitempty"`
	Tags      []string `json:"tags,omitempty"`
}

type ModelConfig struct {
	ProviderID    string         `json:"provider_id"`
	ModelID       string         `json:"model_id"`
	IsCustom      bool           `json:"is_custom"`
	Operation     string         `json:"operation"`
	DisplayName   string         `json:"display_name"`
	PublicID      string         `json:"public_id"`
	Enabled       bool           `json:"enabled"`
	DefaultVoice  string         `json:"default_voice"`
	VoicePolicy   string         `json:"voice_policy"`
	EnabledVoices []string       `json:"enabled_voices"`
	CustomVoices  []CustomVoice  `json:"custom_voices"`
	DefaultExtra  map[string]any `json:"default_extra"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

type FallbackTarget struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
	VoiceID    string `json:"voice_id,omitempty"`
}

type FallbackAlias struct {
	ID                 string           `json:"id"`
	Type               string           `json:"type"`
	Strategy           string           `json:"strategy"`
	OnUnsupportedParam string           `json:"on_unsupported_param"`
	Targets            []FallbackTarget `json:"targets"`
	Enabled            bool             `json:"enabled"`
	UpdatedAt          time.Time        `json:"updated_at"`
}

type APIKey struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	OwnerTag          string     `json:"owner_tag"`
	KeyHash           string     `json:"-"`
	KeyPrefix         string     `json:"key_prefix"`
	AllowedModels     []string   `json:"allowed_models"`
	RPMLimit          int        `json:"rpm_limit"`
	DailyCharLimit    int        `json:"daily_char_limit"`
	DailyAudioMSLimit int        `json:"daily_audio_ms_limit"`
	Status            string     `json:"status"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
}

type UsageEvent struct {
	ID            int64     `json:"id"`
	RequestID     string    `json:"request_id"`
	APIKeyID      string    `json:"api_key_id"`
	ProviderID    string    `json:"provider_id"`
	ModelPublicID string    `json:"model_public_id"`
	Operation     string    `json:"operation"`
	Mode          string    `json:"mode"`
	StatusCode    int       `json:"status_code"`
	TTFAMs        int       `json:"ttfa_ms"`
	DurationMS    int       `json:"duration_ms"`
	Chars         int       `json:"chars"`
	AudioMS       int       `json:"audio_ms"`
	CreatedAt     time.Time `json:"created_at"`
}

type UsageModelStats struct {
	ModelPublicID string  `json:"model_public_id"`
	ProviderID    string  `json:"provider_id"`
	Operation     string  `json:"operation"`
	Requests      int64   `json:"requests"`
	Errors        int64   `json:"errors"`
	AvgTTFAMs     float64 `json:"avg_ttfa_ms"`
	TotalChars    int64   `json:"total_chars"`
	TotalAudioMS  int64   `json:"total_audio_ms"`
}

type UsageOverview struct {
	WindowHours  int               `json:"window_hours"`
	Requests     int64             `json:"requests"`
	Errors       int64             `json:"errors"`
	AvgTTFAMs    float64           `json:"avg_ttfa_ms"`
	TotalChars   int64             `json:"total_chars"`
	TotalAudioMS int64             `json:"total_audio_ms"`
	ByModel      []UsageModelStats `json:"by_model"`
	Recent       []UsageEvent      `json:"recent"`
}

type AuditLog struct {
	ID           int64          `json:"id"`
	Actor        string         `json:"actor"`
	Action       string         `json:"action"`
	ResourceType string         `json:"resource_type"`
	ResourceID   string         `json:"resource_id"`
	Detail       map[string]any `json:"detail"`
	CreatedAt    time.Time      `json:"created_at"`
}

type SnapshotData struct {
	Providers []Provider
	Keys      []ProviderKey
	Models    []ModelConfig
	Aliases   []FallbackAlias
	APIKeys   []APIKey
}
