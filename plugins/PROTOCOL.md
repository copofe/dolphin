# Voice Plugin Protocol v1

Dolphin supports language-agnostic external vendor plugins (Python, TypeScript/Node, Go, Rust, etc.) without modifying or recompiling the gateway binary.

## Deployment Modes

### 1. Local Process Plugin (Recommended for quick custom adapters)
Place a folder under your configured `plugins.dir` (default `plugins/` in `gateway.yaml`) containing a `plugin.yaml`:

```yaml
id: my-vendor
name: My Custom Voice Vendor
command: ["python3", "plugin.py"]
timeout_sec: 30
```

When Dolphin starts (or when clicking **Reload Plugins** in the Admin UI), it spawns `command` with:
- `DOLPHIN_PLUGIN_SOCKET`: path to a local Unix Domain Socket the plugin must listen on.
- `DOLPHIN_PLUGIN_TOKEN`: per-launch Bearer token (`Authorization: Bearer <token>`).
- `DOLPHIN_PLUGIN_ID`: plugin ID from `plugin.yaml`.

### 2. Remote Microservice Plugin (Docker / Kubernetes / Separate Host)
Run the plugin as an HTTP(S) service and register it in `gateway.yaml` under `plugins.remote` or dynamically in the Admin UI (**插件 → 挂载远程插件**).

> Architecture overview and roadmap for non-driver roles (`middleware` / `hook`): see [`docs/plugin-architecture.md`](../docs/plugin-architecture.md).

---

## HTTP + WebSocket Endpoints

All endpoints receive `Authorization: Bearer <token>` when a token is configured.

### `GET /manifest` (Required)
Each field in `config_schema` declares `scope` as `provider` for shared connection settings or `account` for per-account values. Use `secret: true` only on account fields that must be masked.

Optional extension metadata fields:
- `protocol_version`: protocol version string (defaults to `"1"`).
- `roles`: declared plugin roles array (`["driver"]` by default; supports `"driver"`, `"middleware"`, and `"hook"`).
- `options_schema`: plugin-level configuration fields (`ConfigField[]`) rendered in the Admin UI under **插件 → 配置**; saved values are forwarded to plugin requests via `config._meta.plugin_options`.

Returns a JSON `Manifest` declaring vendor metadata, credential form schema (`config_schema`), capabilities, and preset models (`static_models`, including self-describing `params` / `extra_params`).

```json
{
  "protocol_version": "1",
  "roles": ["driver"],
  "id": "elevenlabs",
  "name": "ElevenLabs",
  "description": "High-expressive multilingual TTS",
  "optional_auth": false,
  "options_schema": [
    {"key": "proxy_url", "label": "出口代理", "type": "string", "placeholder": "http://127.0.0.1:7890"}
  ],
  "config_schema": [
    {"key": "api_key", "label": "API Key", "type": "string", "scope": "account", "secret": true, "required": true}
  ],
  "capabilities": {"dynamic_voices": true, "streaming_tts": true},
  "static_models": [
    {
      "id": "eleven_multilingual_v2",
      "display_name": "Multilingual v2",
      "operation": "tts",
      "modes": ["sync", "stream"],
      "audio": {
        "formats": ["mp3", "pcm"],
        "sample_rates": [24000, 44100],
        "channels": [1],
        "default": {"format": "mp3", "sample_rate": 24000, "channels": 1}
      },
      "extra_params": {
        "stability": {"type": "number", "label": "稳定性", "min": 0, "max": 1, "default": 0.5}
      },
      "allow_unknown_extra": true
    }
  ]
}
```

### `POST /health` (Optional)
Body: `{"config": { ...merged settings & decrypted secrets..., "_meta": {"provider_id":"...","account_id":"...","fingerprint":"...","region":"...","base_url":"...","custom_base_url":"..."} }}`
Return `200 OK` if credentials are valid, or `401`/`4xx`/`5xx` JSON error. If omitted (`404`), the gateway verifies liveness via `GET /manifest` and reports `probed: false` to Admin UI.

### `POST /models` (Optional)
Body: `{"config": { ... }}`  
Return `{"models": [ModelSpec...]}`. Return `404`/`501` to use `manifest.static_models`.

### `POST /voices` (Optional)
Body: `{"config": { ... }, "model_id": "..."}`  
Return `{"voices": [{"id": "...", "name": "...", "languages": ["zh","en"], "gender": "female", "tags": ["..."]}]}`.

### `POST /voices/clone` (Optional, when `capabilities.voice_clone: true`)
`multipart/form-data`:
- `file` (optional when `audio_url` is set): raw reference audio file
- `payload`: JSON string containing `config`, `model`, `voice_id`, `name`, `audio_url`, `audio_format`, `prompt_text`, `preview_text`, `language`, `extra`

Response (`200 OK`):
```json
{
  "voice_id": "plug_clone_001",
  "name": "Custom Clone",
  "source": "clone",
  "status": "ready",
  "model_scoped": false,
  "preview_audio_base64": "...",
  "preview_format": "mp3",
  "preview_url": "",
  "languages": ["zh"],
  "metadata": {}
}
```
Return `404`/`405`/`501` if voice cloning is unsupported.

### `POST /voices/design` (Optional, when `capabilities.voice_design: true`)
Body: `{"config": {...}, "model": "...", "voice_id": "(optional custom ID)", "name": "...", "prompt": "...", "preview_text": "...", "language": "zh", "extra": {}}`  
Response (`200 OK`): same JSON schema as `/voices/clone` (`source: "design"`).

### `POST /voices/status` (Optional)
Body: `{"config": {...}, "model": "...", "voice_id": "...", "metadata": {}}`  
Response (`200 OK`): `{"voice_id": "...", "status": "training|ready|failed", "status_message": "", "preview_url": ""}`.

### `POST /voices/delete` (Optional)
Body: `{"config": {...}, "model": "...", "voice_id": "...", "source": "clone|design", "metadata": {}}`  
Response: `200 OK`. Return `404`/`405`/`501` if deletion is unsupported.

### `POST /tts`
Body:
```json
{
  "config": {"api_key": "..."},
  "model": "eleven_multilingual_v2",
  "voice": "rachel",
  "input": "Hello world",
  "input_format": "text",
  "mode": "sync",
  "audio": {"format": "mp3", "sample_rate": 24000, "channels": 1},
  "speed": 1.0,
  "language": "en",
  "instructions": "",
  "extra": {"stability": 0.6}
}
```
Response: **raw streaming audio body** with `Content-Type: audio/mpeg` (or `audio/wav`, `audio/pcm`, etc.) and optional headers `X-Audio-Format`, `X-Audio-Sample-Rate`, `X-Audio-Channels`.

### `POST /asr`
`multipart/form-data`:
- `file`: raw uploaded audio file
- `payload`: JSON string containing `config`, `model`, `language`, `prompt`, `timestamps`, `diarize`, `audio_info` (`format`, `sample_rate`, `channels`, `codec`, `duration_ms`), `extra`

Response: `200 OK` JSON:
```json
{
  "text": "Hello world",
  "language": "en",
  "duration_ms": 1500,
  "segments": [{"start_ms": 0, "end_ms": 1500, "text": "Hello world"}]
}
```

### `WS /stream` (Optional, for duplex TTS / realtime ASR)
1. Gateway sends first JSON text frame: `{"type":"start","config":{...},"operation":"tts"|"asr","mode":"duplex"|"realtime","model":"...","audio":{...},"language":"...","tts":{...},"extra":{...}}`.
2. Subsequent frames:
   - Gateway → Plugin: JSON `{"type":"text","text":"..."}` / `{"type":"flush"}` / `{"type":"commit"}` / `{"type":"finish"}` / `{"type":"cancel"}`, or pure **Binary** frames (for realtime ASR audio upload).
   - Plugin → Gateway: pure **Binary** frames (for streaming TTS audio output), or JSON `{"type":"ready"|"partial"|"final"|"vad_start"|"vad_end"|"alignment"|"done"|"error", "status":422, "retry_after":3, ...}`.

---

## Middleware & Hook Endpoints (Optional, declared via `roles`)

Plugins that include `"middleware"` or `"hook"` in `manifest.roles` do not need to implement driver endpoints (`/tts`, `/asr`, etc.) unless `"driver"` is also present in `roles`. Unimplemented middleware seams may return `404`/`501` and are treated as `continue`.

### `POST /middleware/before-route` (Sync Middleware)
Called before routing on HTTP `/v1/audio/speech`, `/v1/audio/transcriptions` and WebSocket `/v1/audio/speech/stream`, `/v1/audio/transcriptions/stream`.

Request body:
```json
{
  "input": {
    "request_id": "req_...",
    "api_key_id": "key_...",
    "operation": "tts",
    "mode": "sync",
    "model": "local-kokoro/kokoro",
    "voice": "af_heart",
    "input": "Hello world",
    "language": "en",
    "extra": {}
  },
  "plugin_options": {}
}
```

Response (`200 OK`):
```json
{"action": "continue"}
```
or mutate control-plane fields (only present fields are overwritten; setting an `extra` key to `null` deletes it):
```json
{
  "action": "modify",
  "patch": {"input": "Sanitized text", "extra": {"speed_tag": "fast"}}
}
```
or reject the request immediately:
```json
{
  "action": "reject",
  "status": 400,
  "code": "CONTENT_BLOCKED",
  "message": "请求包含禁止词"
}
```

### `POST /middleware/after-asr` (Sync Middleware)
Called on HTTP `/v1/audio/transcriptions` after driver transcription completes, before returning JSON to the client.

Request body:
```json
{
  "input": {
    "request_id": "req_...",
    "api_key_id": "key_...",
    "provider_id": "local-asr",
    "model": "local-asr/whisper",
    "text": "raw transcript",
    "language": "zh",
    "duration_ms": 1500,
    "segments": [{"start_ms": 0, "end_ms": 1500, "text": "raw transcript"}]
  },
  "plugin_options": {}
}
```
Response (`200 OK`): same `continue` / `modify` (`patch` supports `text`, `language`, `segments`) / `reject` contract.

### `POST /hook/event` (Async Hook)
Delivered asynchronously via a bounded background queue (`1024`) without blocking client responses.

Request body:
```json
{
  "event": "usage",
  "data": {
    "request_id": "req_...",
    "api_key_id": "key_...",
    "provider_id": "local-kokoro",
    "model_public_id": "local-kokoro/kokoro",
    "operation": "tts",
    "mode": "sync",
    "status_code": 200,
    "ttfa_ms": 42,
    "duration_ms": 120,
    "chars": 11,
    "audio_ms": 0
  },
  "plugin_options": {}
}
```

### Error Format
Return appropriate HTTP status (`400`, `401`, `422`, `429` with optional `Retry-After` header, `502`, `503`) with JSON body `{"code": "...", "message": "..."}`.
