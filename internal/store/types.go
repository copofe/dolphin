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

type AccountSettings struct {
	Name          string `json:"name"`
	Priority      int    `json:"priority"`
	Enabled       bool   `json:"enabled"`
	MaxConcurrent int    `json:"max_concurrent"`
	RPMLimit      int    `json:"rpm_limit"`
}

type Account struct {
	AccountSettings
	ID               string    `json:"id"`
	ProviderID       string    `json:"provider_id"`
	SecretCiphertext string    `json:"-"`
	Fingerprint      string    `json:"fingerprint"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type CustomVoice struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	AccountID  string   `json:"account_id,omitempty"`
	Languages  []string `json:"languages,omitempty"`
	Gender     string   `json:"gender,omitempty"`
	Category   string   `json:"category,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	PreviewURL string   `json:"preview_url,omitempty"`
}

type AudioFormatSpec struct {
	Format     string `json:"format,omitempty"`
	SampleRate int    `json:"sample_rate,omitempty"`
	Channels   int    `json:"channels,omitempty"`
}

type AudioSpecOverride struct {
	Formats     []string         `json:"formats"`
	SampleRates []int            `json:"sample_rates"`
	Channels    []int            `json:"channels"`
	Default     *AudioFormatSpec `json:"default,omitempty"`
}

type ParamSpecOverride struct {
	Type        string                       `json:"type"`
	Label       string                       `json:"label,omitempty"`
	Description string                       `json:"description,omitempty"`
	Placeholder string                       `json:"placeholder,omitempty"`
	Min         *float64                     `json:"min,omitempty"`
	Max         *float64                     `json:"max,omitempty"`
	Enum        []any                        `json:"enum,omitempty"`
	Default     any                          `json:"default,omitempty"`
	Items       *ParamSpecOverride           `json:"items,omitempty"`
	Properties  map[string]ParamSpecOverride `json:"properties,omitempty"`
}

type VoiceCapabilitiesOverride struct {
	Preset        *bool    `json:"preset,omitempty"`
	Clone         string   `json:"clone,omitempty"`         // "" | "asset" | "inline"
	Design        string   `json:"design,omitempty"`        // "" | "asset" | "inline"
	VoiceIDMode   string   `json:"voice_id_mode,omitempty"` // "auto" | "optional" | "required"
	CloneFormats  []string `json:"clone_formats,omitempty"`
	MaxCloneBytes int64    `json:"max_clone_bytes,omitempty"`
}

type ModelSpecOverride struct {
	Description       string                       `json:"description,omitempty"`
	Modes             []string                     `json:"modes,omitempty"`
	InputFormats      []string                     `json:"input_formats,omitempty"`
	Audio             *AudioSpecOverride           `json:"audio,omitempty"`
	Languages         []string                     `json:"languages,omitempty"`
	VoiceCapabilities *VoiceCapabilitiesOverride   `json:"voice_capabilities,omitempty"`
	Params            map[string]ParamSpecOverride `json:"params"`
	ExtraParams       map[string]ParamSpecOverride `json:"extra_params"`
	AllowUnknownExtra *bool                        `json:"allow_unknown_extra,omitempty"`
}

type ManagedVoice struct {
	ID              string         `json:"id"`
	ProviderID      string         `json:"provider_id"`
	AccountID       string         `json:"account_id"`
	ModelID         string         `json:"model_id"`
	VoiceID         string         `json:"voice_id"`
	Name            string         `json:"name"`
	Source          string         `json:"source"` // clone | design
	Status          string         `json:"status"` // training | ready | failed
	StatusMessage   string         `json:"status_message,omitempty"`
	CreatorAPIKeyID string         `json:"creator_api_key_id,omitempty"`
	Languages       []string       `json:"languages"`
	Prompt          string         `json:"prompt,omitempty"`
	PreviewText     string         `json:"preview_text,omitempty"`
	PreviewFormat   string         `json:"preview_format,omitempty"`
	PreviewURL      string         `json:"preview_url,omitempty"`
	Metadata        map[string]any `json:"metadata"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

type PluginRecord struct {
	ID              string         `json:"id"`
	Source          string         `json:"source"`    // ui | dir | config
	Transport       string         `json:"transport"` // remote | process | script
	Enabled         bool           `json:"enabled"`
	Priority        int            `json:"priority"`
	Endpoint        string         `json:"endpoint"`
	TokenCiphertext string         `json:"-"`
	TimeoutMS       int            `json:"timeout_ms"`
	FailPolicy      string         `json:"fail_policy"` // open | closed
	Options         map[string]any `json:"options"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

type ModelConfig struct {
	ProviderID    string             `json:"provider_id"`
	ModelID       string             `json:"model_id"`
	IsCustom      bool               `json:"is_custom"`
	Operation     string             `json:"operation"`
	DisplayName   string             `json:"display_name"`
	PublicID      string             `json:"public_id"`
	Enabled       bool               `json:"enabled"`
	DefaultVoice  string             `json:"default_voice"`
	VoicePolicy   string             `json:"voice_policy"`
	EnabledVoices []string           `json:"enabled_voices"`
	CustomVoices  []CustomVoice      `json:"custom_voices"`
	Spec          *ModelSpecOverride `json:"spec,omitempty"`
	UpdatedAt     time.Time          `json:"updated_at"`
}

type RouteTarget struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
	AccountID  string `json:"account_id,omitempty"`
	VoiceID    string `json:"voice_id,omitempty"`
	Weight     int    `json:"weight,omitempty"`
}

type RouteRuleMatch struct {
	Languages  []string `json:"languages,omitempty"`
	Modes      []string `json:"modes,omitempty"`
	MinChars   int      `json:"min_chars,omitempty"`
	MaxChars   int      `json:"max_chars,omitempty"`
	Diarize    *bool    `json:"diarize,omitempty"`
	Timestamps *bool    `json:"timestamps,omitempty"`
	APIKeyIDs  []string `json:"api_key_ids,omitempty"`
}

type RouteRule struct {
	Name   string         `json:"name,omitempty"`
	Match  RouteRuleMatch `json:"match"`
	Action string         `json:"action"` // prefer | only
	Target RouteTarget    `json:"target"`
}

type Route struct {
	ID                 string        `json:"id"`
	Type               string        `json:"type"`
	Description        string        `json:"description,omitempty"`
	Strategy           string        `json:"strategy"`
	PinnedTarget       string        `json:"pinned_target,omitempty"`
	OnUnsupportedParam string        `json:"on_unsupported_param"`
	Targets            []RouteTarget `json:"targets"`
	Rules              []RouteRule   `json:"rules"`
	Enabled            bool          `json:"enabled"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

type APIKey struct {
	MaxConcurrent     int        `json:"max_concurrent"`
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	KeyHash           string     `json:"-"`
	KeyPrefix         string     `json:"key_prefix"`
	KeyCiphertext     string     `json:"-"`
	HasSecret         bool       `json:"has_secret"`
	Scopes            []string   `json:"scopes"`
	AllowedModels     []string   `json:"allowed_models"`
	MaxVoices         int        `json:"max_voices"`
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
	RouteID       string    `json:"route_id,omitempty"`
	RouteAttempts int       `json:"route_attempts,omitempty"`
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
	Accounts  []Account
	Models    []ModelConfig
	Voices    []ManagedVoice
	Routes    []Route
	APIKeys   []APIKey
}
