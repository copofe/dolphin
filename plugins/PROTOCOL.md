# Voice Plugin Protocol v1

Voice Gateway v3 supports language-agnostic external vendor plugins (Python, TypeScript/Node, Go, Rust, etc.) without modifying or recompiling the gateway binary.

## Deployment Modes

### 1. Local Process Plugin (Recommended for quick custom adapters)
Place a folder under your configured `plugins.dir` (default `./plugins/installed/` or any directory configured in `gateway.yaml`) containing a `plugin.yaml`:

```yaml
id: my-vendor
name: My Custom Voice Vendor
command: ["python3", "plugin.py"]
timeout_sec: 30
```

When Voice Gateway starts (or when clicking **Reload Plugins** in the Admin UI), it spawns `command` with:
- `VG_PLUGIN_SOCKET`: path to a local Unix Domain Socket the plugin must listen on.
- `VG_PLUGIN_TOKEN`: per-launch Bearer token (`Authorization: Bearer <token>`).
- `VG_PLUGIN_ID`: plugin ID from `plugin.yaml`.

### 2. Remote Microservice Plugin (Docker / Kubernetes / Separate Host)
Run the plugin as an HTTP(S) service and register it in `gateway.yaml` under `plugins.remote` or dynamically in the Admin UI (**厂商与插件 → 添加远程插件**).

---

## HTTP + WebSocket Endpoints

All endpoints receive `Authorization: Bearer <token>` when a token is configured.

### `GET /manifest` (Required)
Returns a JSON `Manifest` declaring vendor metadata, credential form schema (`config_schema`), capabilities, and preset models (`static_models`, including self-describing `params` / `extra_params`).

```json
{
  "id": "elevenlabs",
  "name": "ElevenLabs",
  "description": "High-expressive multilingual TTS",
  "optional_auth": false,
  "config_schema": [
    {"key": "api_key", "label": "API Key", "type": "string", "secret": true, "required": true}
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
Body: `{"config": { ...merged settings & decrypted secrets... }}`  
Return `200 OK` if credentials are valid, or `401`/`4xx`/`5xx` JSON error. If omitted (`404`), the gateway falls back to `GET /manifest`.

### `POST /models` (Optional)
Body: `{"config": { ... }}`  
Return `{"models": [ModelSpec...]}`. Return `404`/`501` to use `manifest.static_models`.

### `POST /voices` (Optional)
Body: `{"config": { ... }, "model_id": "..."}`  
Return `{"voices": [{"id": "...", "name": "...", "languages": ["zh","en"], "gender": "female", "tags": ["..."]}]}`.

### `POST /tts`
Body:
```json
{
  "config": {"api_key": "..."},
  "model": "eleven_multilingual_v2",
  "voice": "rachel",
  "input": "Hello world",
  "input_format": "text",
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
- `payload`: JSON string containing `config`, `model`, `language`, `prompt`, `timestamps`, `diarize`, `audio_info`, `extra`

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
1. Gateway sends first JSON text frame: `{"type":"start","config":{...},"operation":"tts"|"asr","mode":"duplex"|"realtime","model":"...","audio":{...},"tts":{...},"extra":{...}}`.
2. Subsequent frames:
   - Gateway → Plugin: JSON `{"type":"text","text":"..."}` / `{"type":"flush"}` / `{"type":"commit"}` / `{"type":"finish"}` / `{"type":"cancel"}`, or pure **Binary** frames (for realtime ASR audio upload).
   - Plugin → Gateway: pure **Binary** frames (for streaming TTS audio output), or JSON `{"type":"partial"|"final"|"alignment"|"done"|"error", ...}`.

### Error Format
Return appropriate HTTP status (`400`, `401`, `422`, `429` with optional `Retry-After` header, `502`, `503`) with JSON body `{"code": "...", "message": "..."}`.
