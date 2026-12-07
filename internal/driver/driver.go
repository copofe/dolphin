package driver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"voice-gateway/internal/media"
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
}

type Manifest struct {
	ID              string         `json:"id" yaml:"id"`
	Name            string         `json:"name" yaml:"name"`
	Description     string         `json:"description" yaml:"description"`
	Category        string         `json:"category" yaml:"category"` // builtin | compat | plugin
	Homepage        string         `json:"homepage,omitempty" yaml:"homepage,omitempty"`
	DefaultEndpoint string         `json:"default_endpoint,omitempty" yaml:"default_endpoint,omitempty"`
	Regions         []RegionOption `json:"regions,omitempty" yaml:"regions,omitempty"`
	OptionalAuth    bool           `json:"optional_auth,omitempty" yaml:"optional_auth,omitempty"`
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

type AudioSpec struct {
	Formats     []string     `json:"formats" yaml:"formats"`
	SampleRates []int        `json:"sample_rates,omitempty" yaml:"sample_rates,omitempty"`
	Channels    []int        `json:"channels,omitempty" yaml:"channels,omitempty"`
	Default     media.Format `json:"default" yaml:"default"`
}

type ModelSpec struct {
	ID                     string               `json:"id" yaml:"id"`
	DisplayName            string               `json:"display_name" yaml:"display_name"`
	Operation              string               `json:"operation" yaml:"operation"` // tts | asr
	Description            string               `json:"description,omitempty" yaml:"description,omitempty"`
	Modes                  []string             `json:"modes" yaml:"modes"` // sync | stream | duplex | file | realtime
	Endpoint               string               `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
	Audio                  AudioSpec            `json:"audio" yaml:"audio"`
	Languages              []string             `json:"languages,omitempty" yaml:"languages,omitempty"`
	InputFormats           []string             `json:"input_formats,omitempty" yaml:"input_formats,omitempty"`
	MaxAudioMS             int                  `json:"max_audio_ms,omitempty" yaml:"max_audio_ms,omitempty"`
	SupportsVoiceDiscovery bool                 `json:"supports_voice_discovery,omitempty" yaml:"supports_voice_discovery,omitempty"`
	Status                 string               `json:"status,omitempty" yaml:"status,omitempty"`           // active (default) | deprecated | retired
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
	ID             string              `json:"id" yaml:"id"`
	Name           string              `json:"name" yaml:"name"`
	Languages      []string            `json:"languages,omitempty" yaml:"languages,omitempty"`
	Gender         string              `json:"gender,omitempty" yaml:"gender,omitempty"`
	Category       string              `json:"category,omitempty" yaml:"category,omitempty"`
	Tags           []string            `json:"tags,omitempty" yaml:"tags,omitempty"`
	PreviewURL     string              `json:"preview_url,omitempty" yaml:"preview_url,omitempty"`
	ParamOverrides *VoiceParamOverride `json:"param_overrides,omitempty" yaml:"param_overrides,omitempty"`
}

type ResolvedConfig struct {
	ProviderID  string
	KeyID       string
	Fingerprint string
	Region      string
	BaseURL     string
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

type TTSRequest struct {
	Model          string
	Voice          string
	Input          string
	InputFormat    string // text | ssml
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
