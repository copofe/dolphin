package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"dolphin/internal/media"
)

var (
	ErrUnsupported = errors.New("unsupported driver capability")
	ErrBadConfig   = errors.New("invalid driver configuration")
)

type UpstreamError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *UpstreamError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("upstream HTTP %d (%s): %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("upstream HTTP %d", e.Status)
}

func (e *UpstreamError) IsRetryable() bool {
	return e.Status == 429 || e.Status == 408 || e.Status >= 500
}

type FieldOption struct {
	Value string `json:"value" yaml:"value"`
	Label string `json:"label" yaml:"label"`
}

type ConfigField struct {
	Scope       string        `json:"scope" yaml:"scope"` // provider | account
	Key         string        `json:"key" yaml:"key"`
	Label       string        `json:"label" yaml:"label"`
	Type        string        `json:"type" yaml:"type"` // string | select | boolean | textarea
	Secret      bool          `json:"secret,omitempty" yaml:"secret,omitempty"`
	Required    bool          `json:"required,omitempty" yaml:"required,omitempty"`
	Default     string        `json:"default,omitempty" yaml:"default,omitempty"`
	Options     []FieldOption `json:"options,omitempty" yaml:"options,omitempty"`
	Placeholder string        `json:"placeholder,omitempty" yaml:"placeholder,omitempty"`
	Hint        string        `json:"hint,omitempty" yaml:"hint,omitempty"`
	Advanced    bool          `json:"advanced,omitempty" yaml:"advanced,omitempty"`
}

type RegionOption struct {
	ID       string `json:"id" yaml:"id"`
	Label    string `json:"label" yaml:"label"`
	Endpoint string `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
}

type Capabilities struct {
	DynamicModels bool `json:"dynamic_models,omitempty" yaml:"dynamic_models,omitempty"`
	DynamicVoices bool `json:"dynamic_voices,omitempty" yaml:"dynamic_voices,omitempty"`
	StreamingTTS  bool `json:"streaming_tts,omitempty" yaml:"streaming_tts,omitempty"`
	DuplexTTS     bool `json:"duplex_tts,omitempty" yaml:"duplex_tts,omitempty"`
	RealtimeASR   bool `json:"realtime_asr,omitempty" yaml:"realtime_asr,omitempty"`
	VoiceClone    bool `json:"voice_clone,omitempty" yaml:"voice_clone,omitempty"`
	VoiceDesign   bool `json:"voice_design,omitempty" yaml:"voice_design,omitempty"`
}

type VoiceCapabilities struct {
	Preset        *bool    `json:"preset,omitempty" yaml:"preset,omitempty"`                 // default true; false for stateless-only models
	Clone         string   `json:"clone,omitempty" yaml:"clone,omitempty"`                   // "" | "asset" | "inline"
	Design        string   `json:"design,omitempty" yaml:"design,omitempty"`                 // "" | "asset" | "inline"
	VoiceIDMode   string   `json:"voice_id_mode,omitempty" yaml:"voice_id_mode,omitempty"`   // "auto" | "optional" | "required"
	CloneFormats  []string `json:"clone_formats,omitempty" yaml:"clone_formats,omitempty"`   // e.g. ["wav","mp3","m4a"]
	MaxCloneBytes int64    `json:"max_clone_bytes,omitempty" yaml:"max_clone_bytes,omitempty"`
}

func (vc *VoiceCapabilities) SupportsPreset() bool {
	if vc == nil || vc.Preset == nil {
		return true
	}
	return *vc.Preset
}

type EndpointMode string

const (
	EndpointFixed    EndpointMode = "fixed"
	EndpointOptional EndpointMode = "optional"
	EndpointRequired EndpointMode = "required"
)

type Manifest struct {
	ProtocolVersion string         `json:"protocol_version,omitempty" yaml:"protocol_version,omitempty"`
	Roles           []string       `json:"roles,omitempty" yaml:"roles,omitempty"`
	ID              string         `json:"id" yaml:"id"`
	Name            string         `json:"name" yaml:"name"`
	Description     string         `json:"description" yaml:"description"`
	Category        string         `json:"category" yaml:"category"` // builtin | compat | plugin
	EndpointMode    EndpointMode   `json:"endpoint_mode,omitempty" yaml:"endpoint_mode,omitempty"`
	Homepage        string         `json:"homepage,omitempty" yaml:"homepage,omitempty"`
	DefaultEndpoint string         `json:"default_endpoint,omitempty" yaml:"default_endpoint,omitempty"`
	Regions         []RegionOption `json:"regions,omitempty" yaml:"regions,omitempty"`
	OptionalAuth    bool           `json:"optional_auth,omitempty" yaml:"optional_auth,omitempty"`
	OptionsSchema   []ConfigField  `json:"options_schema,omitempty" yaml:"options_schema,omitempty"`
	ConfigSchema    []ConfigField  `json:"config_schema" yaml:"config_schema"`
	Capabilities    Capabilities   `json:"capabilities" yaml:"capabilities"`
	StaticModels    []ModelSpec    `json:"static_models,omitempty" yaml:"static_models,omitempty"`
}

type ParamSpec struct {
	Type        string               `json:"type" yaml:"type"` // string | number | integer | boolean | array | object | json
	Label       string               `json:"label,omitempty" yaml:"label,omitempty"`
	Description string               `json:"description,omitempty" yaml:"description,omitempty"`
	Placeholder string               `json:"placeholder,omitempty" yaml:"placeholder,omitempty"`
	Min         *float64             `json:"min,omitempty" yaml:"min,omitempty"`
	Max         *float64             `json:"max,omitempty" yaml:"max,omitempty"`
	Enum        []any                `json:"enum,omitempty" yaml:"enum,omitempty"`
	Default     any                  `json:"default,omitempty" yaml:"default,omitempty"`
	Items       *ParamSpec           `json:"items,omitempty" yaml:"items,omitempty"`
	Properties  map[string]ParamSpec `json:"properties,omitempty" yaml:"properties,omitempty"`
}

type AudioFormatRule struct {
	SampleRates       []int    `json:"sample_rates,omitempty" yaml:"sample_rates,omitempty"`
	DefaultSampleRate int      `json:"default_sample_rate,omitempty" yaml:"default_sample_rate,omitempty"`
	Channels          []int    `json:"channels,omitempty" yaml:"channels,omitempty"`
	Modes             []string `json:"modes,omitempty" yaml:"modes,omitempty"`
}

type AudioSpec struct {
	Formats     []string                   `json:"formats" yaml:"formats"`
	SampleRates []int                      `json:"sample_rates,omitempty" yaml:"sample_rates,omitempty"`
	Channels    []int                      `json:"channels,omitempty" yaml:"channels,omitempty"`
	FormatRules map[string]AudioFormatRule `json:"format_rules,omitempty" yaml:"format_rules,omitempty"`
	Default     media.Format               `json:"default" yaml:"default"`
}

type ModelSpec struct {
	ID                     string               `json:"id" yaml:"id"`
	DisplayName            string               `json:"display_name" yaml:"display_name"`
	Operation              string               `json:"operation" yaml:"operation"` // tts | asr
	Description            string               `json:"description,omitempty" yaml:"description,omitempty"`
	Modes                  []string             `json:"modes" yaml:"modes"` // sync | stream | duplex | file | realtime
	Protocol               string               `json:"protocol,omitempty" yaml:"protocol,omitempty"`
	Regions                []string             `json:"regions,omitempty" yaml:"regions,omitempty"`
	AuthModes              []string             `json:"auth_modes,omitempty" yaml:"auth_modes,omitempty"`
	Endpoint               string               `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
	Audio                  AudioSpec            `json:"audio" yaml:"audio"`
	Languages              []string             `json:"languages,omitempty" yaml:"languages,omitempty"`
	InputFormats           []string             `json:"input_formats,omitempty" yaml:"input_formats,omitempty"`
	MaxAudioMS             int                  `json:"max_audio_ms,omitempty" yaml:"max_audio_ms,omitempty"`
	MaxRealtimeAudioMS     int                  `json:"max_realtime_audio_ms,omitempty" yaml:"max_realtime_audio_ms,omitempty"`
	SupportsVoiceDiscovery bool                 `json:"supports_voice_discovery,omitempty" yaml:"supports_voice_discovery,omitempty"`
	VoiceCapabilities      *VoiceCapabilities   `json:"voice_capabilities,omitempty" yaml:"voice_capabilities,omitempty"`
	Status                 string               `json:"status,omitempty" yaml:"status,omitempty"`           // active (default) | deprecated | retired
	Recommended            bool                 `json:"recommended,omitempty" yaml:"recommended,omitempty"` // flagship model auto-enabled on quick onboarding
	SunsetAt               string               `json:"sunset_at,omitempty" yaml:"sunset_at,omitempty"`     // ISO date e.g. 2027-01-06
	ReplacedBy             string               `json:"replaced_by,omitempty" yaml:"replaced_by,omitempty"` // recommended replacement model ID
	Params                 map[string]ParamSpec `json:"params,omitempty" yaml:"params,omitempty"`
	ExtraParams            map[string]ParamSpec `json:"extra_params,omitempty" yaml:"extra_params,omitempty"`
	AllowUnknownExtra      bool                 `json:"allow_unknown_extra" yaml:"allow_unknown_extra"`
}

type VoiceParamOverride struct {
	Params      map[string]ParamSpec `json:"params,omitempty" yaml:"params,omitempty"`
	ExtraParams map[string]ParamSpec `json:"extra_params,omitempty" yaml:"extra_params,omitempty"`
}

type VoiceSpec struct {
	ID              string              `json:"id" yaml:"id"`
	Name            string              `json:"name" yaml:"name"`
	AccountID       string              `json:"account_id,omitempty" yaml:"account_id,omitempty"`
	Languages       []string            `json:"languages,omitempty" yaml:"languages,omitempty"`
	Gender          string              `json:"gender,omitempty" yaml:"gender,omitempty"`
	Category        string              `json:"category,omitempty" yaml:"category,omitempty"`
	Status          string              `json:"status,omitempty" yaml:"status,omitempty"` // ready | training | failed
	Prompt          string              `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	Managed         bool                `json:"managed,omitempty" yaml:"managed,omitempty"`
	CreatorAPIKeyID string              `json:"-" yaml:"-"`
	Tags            []string            `json:"tags,omitempty" yaml:"tags,omitempty"`
	PreviewURL      string              `json:"preview_url,omitempty" yaml:"preview_url,omitempty"`
	ParamOverrides  *VoiceParamOverride `json:"param_overrides,omitempty" yaml:"param_overrides,omitempty"`
}

type ResolvedConfig struct {
	ProviderID  string
	AccountID   string
	Fingerprint string
	Region      string
	BaseURL     string // explicit custom override (or test server URL); empty means use driver/region/model defaults
	Values      map[string]any // merged non-secret settings + decrypted secret fields
}

func (c ResolvedConfig) String(key string) string {
	if c.Values == nil {
		return ""
	}
	v, ok := c.Values[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// SelectAuthMode picks the highest-priority supported auth mode whose credentials are available.
// If preferred is non-empty and supported, it is checked before remaining supported modes in order.
func SelectAuthMode(supported []string, preferred string, available func(mode string) bool) (string, bool) {
	if preferred != "" && slices.Contains(supported, preferred) && available(preferred) {
		return preferred, true
	}
	for _, mode := range supported {
		if mode == preferred {
			continue
		}
		if available(mode) {
			return mode, true
		}
	}
	return "", false
}

type TTSRequest struct {
	Model          string
	Voice          string
	Input          string
	InputFormat    string // text | ssml
	Mode           string // sync | stream
	Audio          media.Format
	Speed          *float64
	Language       string
	Instructions   string
	AllowTranscode bool `json:"-"`
	Extra          map[string]any
}

type AudioMeta struct {
	Format      media.Format
	ContentType string
}

type ASRRequest struct {
	Model      string
	Reader     io.Reader
	Filename   string
	AudioInfo  media.Info
	Language   string
	Prompt     string
	Timestamps string // none | segment | word
	Diarize    bool
	Extra      map[string]any
}

type Segment struct {
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
	Text    string `json:"text"`
	Speaker string `json:"speaker,omitempty"`
}

type Word struct {
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
	Word    string `json:"word"`
	Speaker string `json:"speaker,omitempty"`
}

type Transcript struct {
	Text       string         `json:"text"`
	Language   string         `json:"language,omitempty"`
	DurationMS int64          `json:"duration_ms,omitempty"`
	Segments   []Segment      `json:"segments,omitempty"`
	Words      []Word         `json:"words,omitempty"`
	Extra      map[string]any `json:"extra,omitempty"`
}

type StreamStart struct {
	Operation string // tts | asr
	Mode      string // stream | duplex | realtime
	TTS       TTSRequest
	Audio     media.Format
	Language  string
	Model     string
	Extra     map[string]any
}

type StreamInput struct {
	Type  string // text | flush | audio | commit | finish | cancel
	Text  string
	Audio []byte
}

type StreamEvent struct {
	Type      string // ready | audio | alignment | vad_start | vad_end | partial | final | done
	Audio     []byte
	SegmentID string
	Text      string
	Speaker   string
	StartMS   int64
	EndMS     int64
	Extra     map[string]any
}

type StreamSession interface {
	Send(context.Context, StreamInput) error
	Recv(context.Context) (StreamEvent, error)
	Close() error
}

type Driver interface {
	Manifest() Manifest
	ListModels(ctx context.Context, cfg ResolvedConfig) ([]ModelSpec, error)
	ListVoices(ctx context.Context, cfg ResolvedConfig, modelID string) ([]VoiceSpec, error)
	Synthesize(ctx context.Context, cfg ResolvedConfig, req TTSRequest) (io.ReadCloser, AudioMeta, error)
	Transcribe(ctx context.Context, cfg ResolvedConfig, req ASRRequest) (Transcript, error)
	OpenStream(ctx context.Context, cfg ResolvedConfig, start StreamStart) (StreamSession, error)
}

// HealthChecker is optionally implemented by drivers that support live credential probing.
type HealthChecker interface {
	HealthCheck(ctx context.Context, cfg ResolvedConfig) error
}

// AuthChecker is optionally implemented by multi-auth drivers to report whether a configured
// credential set satisfies a specific model's auth_modes before runtime dispatch.
type AuthChecker interface {
	CheckModelAuth(cfg ResolvedConfig, modelID string) error
}

// DiscoveredModel represents a raw model candidate returned by an upstream service (e.g. GET /v1/models).
type DiscoveredModel struct {
	ID                 string `json:"id"`
	SuggestedOperation string `json:"suggested_operation,omitempty"` // tts | asr | ""
	OwnedBy            string `json:"owned_by,omitempty"`
}

// ModelProber is optionally implemented by generic/compat drivers that can enumerate raw upstream model IDs
// for user-confirmed import rather than silently caching guessed models.
type ModelProber interface {
	ProbeModels(ctx context.Context, cfg ResolvedConfig) ([]DiscoveredModel, error)
}

type VoiceCloneRequest struct {
	Model       string
	VoiceID     string // optional custom ID or required slot ID (e.g. volcengine speaker_id)
	Name        string
	Audio       []byte
	Filename    string
	AudioFormat string // wav | mp3 | m4a | ...
	AudioURL    string
	PromptText  string
	PreviewText string
	Language    string
	Extra       map[string]any
}

type VoiceDesignRequest struct {
	Model       string
	VoiceID     string // optional custom ID for newly designed voice
	Name        string
	Prompt      string
	PreviewText string
	Language    string
	Extra       map[string]any
}

type VoiceResult struct {
	VoiceID       string         `json:"voice_id"`
	Name          string         `json:"name,omitempty"`
	Source        string         `json:"source"` // clone | design
	Status        string         `json:"status"` // ready | training | failed
	StatusMessage string         `json:"status_message,omitempty"`
	ModelScoped   bool           `json:"model_scoped,omitempty"`
	PreviewAudio  []byte         `json:"-"`
	PreviewFormat string         `json:"preview_format,omitempty"`
	PreviewURL    string         `json:"preview_url,omitempty"`
	Languages     []string       `json:"languages,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

// VoiceCloner is optionally implemented by drivers supporting stateful voice cloning (asset creation).
type VoiceCloner interface {
	CloneVoice(ctx context.Context, cfg ResolvedConfig, req VoiceCloneRequest) (VoiceResult, error)
}

// VoiceDesigner is optionally implemented by drivers supporting stateful prompt-based voice design.
type VoiceDesigner interface {
	DesignVoice(ctx context.Context, cfg ResolvedConfig, req VoiceDesignRequest) (VoiceResult, error)
}

// VoiceManager is optionally implemented by drivers supporting status polling and deletion of managed voices.
type VoiceManager interface {
	GetVoiceStatus(ctx context.Context, cfg ResolvedConfig, modelID, voiceID string, meta map[string]any) (VoiceResult, error)
	DeleteVoice(ctx context.Context, cfg ResolvedConfig, modelID, voiceID, source string, meta map[string]any) error
}
