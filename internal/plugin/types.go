package plugin

import (
	"context"

	"dolphin/internal/config"
	"dolphin/internal/driver"
)

type Info struct {
	ID              string               `json:"id"`
	Name            string               `json:"name"`
	Description     string               `json:"description,omitempty"`
	ProtocolVersion string               `json:"protocol_version,omitempty"`
	Roles           []string             `json:"roles"`
	Transport       string               `json:"transport"` // process | remote | script
	Source          string               `json:"source"`    // dir | config | ui
	Enabled         bool                 `json:"enabled"`
	Status          string               `json:"status"` // running | disabled | error | starting | restarting
	Endpoint        string               `json:"endpoint,omitempty"`
	Priority        int                  `json:"priority"`
	TimeoutMS       int                  `json:"timeout_ms"`
	FailPolicy      string               `json:"fail_policy"` // open | closed
	Options         map[string]any       `json:"options"`
	OptionsSchema   []driver.ConfigField `json:"options_schema,omitempty"`
	Error           string               `json:"error,omitempty"`
}

type SavedState struct {
	ID         string
	Source     string // ui | dir | config
	Transport  string // remote | process | script
	Enabled    bool
	Priority   int
	Endpoint   string
	Token      string
	TimeoutMS  int
	FailPolicy string // open | closed
	Options    map[string]any
}

type Update struct {
	Enabled    *bool
	Priority   *int
	TimeoutMS  *int
	FailPolicy *string
	Options    map[string]any // nil means unchanged
}

type BeforeRouteInput struct {
	RequestID    string         `json:"request_id"`
	APIKeyID     string         `json:"api_key_id,omitempty"`
	Operation    string         `json:"operation"` // tts | asr
	Mode         string         `json:"mode"`      // sync | stream | duplex | file | realtime
	Model        string         `json:"model"`
	Voice        string         `json:"voice,omitempty"`
	Input        string         `json:"input,omitempty"`
	InputFormat  string         `json:"input_format,omitempty"`
	Speed        *float64       `json:"speed,omitempty"`
	Language     string         `json:"language,omitempty"`
	Instructions string         `json:"instructions,omitempty"`
	Prompt       string         `json:"prompt,omitempty"`
	Extra        map[string]any `json:"extra,omitempty"`
}

type AfterASRInput struct {
	RequestID  string           `json:"request_id"`
	APIKeyID   string           `json:"api_key_id,omitempty"`
	ProviderID string           `json:"provider_id"`
	Model      string           `json:"model"`
	Text       string           `json:"text"`
	Language   string           `json:"language,omitempty"`
	DurationMS int              `json:"duration_ms,omitempty"`
	Segments   []driver.Segment `json:"segments,omitempty"`
}

type Controller interface {
	LoadAll(ctx context.Context) error
	List() []Info
	Reload(ctx context.Context) error
	AddRemote(ctx context.Context, cfg config.RemotePluginConfig) (string, error)
	ApplySavedStates(ctx context.Context, saved []SavedState) error
	UpdatePlugin(ctx context.Context, id string, upd Update) (Info, error)
	RemoveRemote(ctx context.Context, id string) error
	RunBeforeRoute(ctx context.Context, in BeforeRouteInput) (BeforeRouteInput, error)
	RunAfterASR(ctx context.Context, in AfterASRInput) (AfterASRInput, error)
	EmitHookEvent(event string, data any)
	Close()
}
