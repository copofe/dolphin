# Dolphin 对外开放接口文档

本文档描述 Dolphin 语音网关**业务面（Business Plane）**对外开放的所有 HTTP 与 WebSocket v2 接口，涵盖健康检查、模型与音色发现、音色复刻/设计管理、HTTP 语音合成与识别，以及纯二进制帧 WebSocket 流式语音合成与实时识别。

> 管理控制台内部接口（`/admin/api/*`，默认监听 `127.0.0.1:8081`）不属于业务对外接口，不在本文档范围内。外部插件协议请参考 [`plugins/PROTOCOL.md`](../plugins/PROTOCOL.md)。

---

## 目录

- [1. 接入基础与通用约定](#1-接入基础与通用约定)
  - [1.1 服务地址与协议](#11-服务地址与协议)
  - [1.2 认证与权限模型](#12-认证与权限模型)
  - [1.3 通用请求头与响应头](#13-通用请求头与响应头)
  - [1.4 错误格式与状态码](#14-错误格式与状态码)
  - [1.5 私有参数 `extra` 与路由透传规则](#15-私有参数-extra-与路由透传规则)
  - [1.6 音频格式约定](#16-音频格式约定)
- [2. 健康检查](#2-健康检查)
  - [2.1 `GET /healthz`](#21-get-healthz)
- [3. 模型与音色发现](#3-模型与音色发现)
  - [3.1 `GET /v1/models`](#31-get-v1models)
  - [3.2 `GET /v1/audio/models`](#32-get-v1audiomodels)
  - [3.3 `GET /v1/audio/voices`](#33-get-v1audiovoices)
- [4. 音色生命周期管理](#4-音色生命周期管理)
  - [4.1 `POST /v1/audio/voices/clone`](#41-post-v1audiovoicesclone)
  - [4.2 `POST /v1/audio/voices/design`](#42-post-v1audiovoicesdesign)
  - [4.3 `GET /v1/audio/voices/{voice_id}`](#43-get-v1audiovoicesvoice_id)
  - [4.4 `DELETE /v1/audio/voices/{voice_id}`](#44-delete-v1audiovoicesvoice_id)
- [5. HTTP 语音合成与识别](#5-http-语音合成与识别)
  - [5.1 `POST /v1/audio/speech`](#51-post-v1audiospeech)
  - [5.2 `POST /v1/audio/transcriptions`](#52-post-v1audiotranscriptions)
- [6. WebSocket v2 实时语音接口](#6-websocket-v2-实时语音接口)
  - [6.1 `WS /v1/audio/speech/stream`](#61-ws-v1audiospeechstream)
  - [6.2 `WS /v1/audio/transcriptions/stream`](#62-ws-v1audiotranscriptionsstream)

---

## 1. 接入基础与通用约定

### 1.1 服务地址与协议

- **默认业务监听地址**：`http://127.0.0.1:8080`（由 `gateway.yaml` 中的 `server.listen_business` 配置）。
- **WebSocket 地址**：`ws://127.0.0.1:8080`（经反向代理启用 TLS 时为 `https://` / `wss://`）。
- **接口路径前缀**：除 `/healthz` 外，所有业务接口均挂载在 `/v1` 下。

### 1.2 认证与权限模型

除 `GET /healthz` 外，所有接口均要求携带有效的业务 API Key（通常形如 `sk-dolphin-...`）。

#### 认证方式

1. **HTTP / 非浏览器 WebSocket 客户端（推荐）**
   ```http
   Authorization: Bearer sk-dolphin-YOUR_API_KEY
   ```
   （前缀 `Bearer ` 与 `bearer ` 均支持。）

2. **浏览器 WebSocket 客户端降级认证**
   浏览器原生 `WebSocket` API 无法自定义 `Authorization` 请求头时，可通过 `Sec-WebSocket-Protocol` 子协议传递凭证：
   ```text
   Sec-WebSocket-Protocol: dolphin.v2, bearer.sk-dolphin-YOUR_API_KEY
   ```
   其中 `dolphin.v2` 为可选协议标识，网关会回传匹配到的子协议。

#### 权限范围（Scopes）

每个 API Key 可配置以下权限范围（创建时默认为 `["tts", "asr"]`）：

| Scope | 说明 | 适用接口 |
| :--- | :--- | :--- |
| `tts` | 语音合成（使用预设音色或常规模型） | `/v1/audio/speech`、`/v1/audio/speech/stream`、`/v1/models`、`/v1/audio/models`、`/v1/audio/voices`、`/v1/audio/voices/{voice_id}`（GET） |
| `asr` | 语音识别（整文件与实时流式） | `/v1/audio/transcriptions`、`/v1/audio/transcriptions/stream`、`/v1/models`、`/v1/audio/models` |
| `voice:clone` | 音色复刻与复刻音色删除；对于无状态直传复刻模型（`voice_capabilities.clone == "inline"` 且不支持预设音色），调用 `/v1/audio/speech` 也需此权限 | `/v1/audio/voices/clone`、`/v1/audio/voices/{voice_id}`（GET/DELETE）、`/v1/audio/voices`、`/v1/audio/models` |
| `voice:design` | 音色设计与设计音色删除；对于无状态直传设计模型（`voice_capabilities.design == "inline"` 且不支持预设音色），调用 `/v1/audio/speech` 也需此权限 | `/v1/audio/voices/design`、`/v1/audio/voices/{voice_id}`（GET/DELETE）、`/v1/audio/voices`、`/v1/audio/models` |

#### 访问控制与配额

- **模型/路由白名单（`allowed_models`）**：支持精确模型 ID（如 `aliyun/cosyvoice-v3-plus`）、路由 ID、`*` 或供应商通配符（如 `minimax/*`）。未命中时返回 `403 FORBIDDEN`。
- **并发与速率限制**：支持单 Key 最大并发、RPM（每分钟请求数）、每日 TTS 字符限额、每日 ASR 音频时长限额（毫秒）及单 Key 最大托管音色数限制（`max_voices`）。超限时返回 `429`。
- **有效期**：若 Key 已过期，返回 `401 UNAUTHORIZED`。

### 1.3 通用请求头与响应头

#### 所有响应均包含的安全与追踪头

| Header | 说明 |
| :--- | :--- |
| `X-Request-Id` | 网关生成的唯一请求追踪 ID（格式 `req_...`） |
| `X-Content-Type-Options` | 固定为 `nosniff` |

#### 语音执行接口响应头（`/v1/audio/speech`、`/v1/audio/transcriptions`）

| Header | 说明 | 示例 |
| :--- | :--- | :--- |
| `X-Voice-Model` | 实际命中的底层模型公共 ID | `minimax/speech-2.8-hd` |
| `X-Voice-Provider` | 实际命中的供应商实例 ID | `minimax` |
| `X-Voice-Mode` | 实际执行模式 | `sync` / `stream` / `file` |
| `X-Voice-TTFA-MS` | 首包音频耗时或执行耗时（毫秒） | `142` |
| `X-Voice-Route` | 若请求传入的是路由 ID，返回该路由 ID | `tts-cn-default` |
| `X-Voice-Route-Rule` | 命中的条件路由规则名称或 `manual_pin`（若有） | `long-text` |
| `X-Voice-Route-Attempts` | 路由发生重试/故障转移时的总尝试次数（仅 `> 1` 时返回） | `2` |
| `X-Voice-Ignored-Params` | 当路由 `on_unsupported_param="ignore"` 时被裁剪的不支持参数列表（逗号分隔） | `instructions,language` |

> **CORS 说明**：非生产环境（`server.env != "production"`）允许任意 `Origin`；生产环境仅放行 `server.admin_origins` 配置的来源，并自动通过 `Access-Control-Expose-Headers` 暴露上述 `X-Request-Id` 与 `X-Voice-*` 响应头。

### 1.4 错误格式与状态码

#### HTTP 错误响应体

所有非 2xx 的 HTTP 错误（以及流式响应在发送首包音频前的失败）均返回统一的 JSON 结构：

```json
{
  "error": {
    "code": "INVALID_PARAMETER",
    "message": "minimax/speech-2.8-hd 不支持参数 instructions"
  }
}
```

> **注意**：`POST /v1/audio/speech` 在 `stream=true` 时会在读取到**首包非空音频字节之后**才提交 HTTP `200 OK` 响应头。若上游在首包之前失败或返回空流，客户端将收到 `502 UPSTREAM_STREAM_ERROR` JSON；若在流式传输中途发生上游异常，网关会中止已提交的 HTTP 连接，客户端会观察到非预期 EOF。

#### WebSocket 错误帧

当握手后的控制面或上游执行出错时，服务端下发文本 JSON 错误帧：

```json
{
  "type": "error",
  "code": "INVALID_PARAMETER",
  "message": "mode=stream 需要在 start 帧提供 input；分段输入请使用 mode=duplex",
  "retry_after": 15
}
```

其中 `retry_after` 为可选字段（仅大于 `0` 时出现，单位：秒）。

#### 常见错误码

| HTTP 状态码 | 错误码 `code` | 含义 |
| :--- | :--- | :--- |
| `400` | `INVALID_JSON` / `INVALID_MULTIPART` / `INVALID_PARAMETER` | JSON 语法错误、多余尾部数据、表单格式错误或不支持的表单字段 |
| `401` | `UNAUTHORIZED` | 缺少或无效的 API Key，或 Key 已过期 |
| `403` | `FORBIDDEN` | API Key 缺少对应 `scope`、模型不在白名单内，或非音色创建者尝试删除 |
| `404` | `MODEL_NOT_FOUND` / `VOICE_NOT_FOUND` / `NOT_FOUND` | 模型未启用/不存在，或托管音色不存在 |
| `413` | `PAYLOAD_TOO_LARGE` | 请求体或上传音频超出大小限制 |
| `422` | `INVALID_ARGUMENT` / `INVALID_PARAMETER` / `INVALID_AUDIO` / `UNSUPPORTED` / `VOICE_TRAINING` | 参数值非法、音频无法解析/超长、模型不支持该模式/参数，或音色仍在训练中 |
| `429` | `CONCURRENCY_LIMITED` / `RATE_LIMITED` / `QUOTA_EXCEEDED` / `VOICE_LIMIT_EXCEEDED` | 超出并发、RPM、每日字符/时长配额或音色创建上限 |
| `500` | `STORE_ERROR` / `TRANSCODE_FAILED` / `INTERNAL_ERROR` | 存储异常、媒体转码失败或内部错误 |
| `502` | `UPSTREAM_FAILED` / `UPSTREAM_HTTP_ERROR` / `UPSTREAM_STREAM_ERROR` / `AUDIO_TOO_LARGE` / `STREAM_ERROR` | 上游调用失败、上游返回空音频，或同步 TTS 输出超出 `48 MiB` 上限 |
| `503` | `NO_AVAILABLE_UPSTREAM` / `ACCOUNT_UNAVAILABLE` / `ROUTE_PIN_UNAVAILABLE` / `PROVIDER_MISCONFIGURED` | 无可用上游账号/通道、路由锁定目标不可用或驱动配置缺失 |

### 1.5 私有参数 `extra` 与路由透传规则

Dolphin 将跨供应商通用参数提升为顶层字段（如 TTS 的 `speed`、`language`、`instructions`、`input_format`，ASR 的 `language`、`prompt`、`timestamps`、`diarize`），并将供应商特有参数统一收口在 `extra` 对象中：

1. **直接指定模型时**：
   - 可使用**扁平写法**：`"extra": {"emotion": "happy", "pitch": 1}`
   - 也可使用**按驱动命名空间隔离写法**：`"extra": {"minimax": {"emotion": "happy"}}`
2. **通过路由 ID 调用时（跨供应商容灾 / 分流）**：
   - 必须使用**驱动命名空间隔离写法**：
     ```json
     "extra": {
       "minimax": { "emotion": "happy" },
       "aliyun": { "volume": 60 }
     }
     ```
   - 路由调度到某个候选目标时，网关仅提取匹配该目标 `driver` 的子对象；未声明对应驱动命名空间时安全忽略，防止参数跨厂商污染。**通过路由调用时，顶层扁平写法会被安全丢弃。**
3. **参数校验策略**：
   - 模型在 `extra_params` 中声明了参数元数据时，网关会按类型、数值区间（`min`/`max`）和枚举（`enum`）严格校验并返回 `422 INVALID_PARAMETER`。
   - 当 `allow_unknown_extra: true` 时，未在元数据中声明的未来参数会直接透传给上游驱动；为 `false` 时，未知参数会触发 `422`。
   - 在路由模式下，若路由配置 `on_unsupported_param: "ignore"`（默认），目标模型不支持的顶层可选参数会自动裁剪并在 `X-Voice-Ignored-Params`（或 WS `ready.ignored_params`）中告知；若配置为 `"error"`，则校验失败并触发报错/尝试下一候选。

### 1.6 音频格式约定

通用音频描述对象 `audio` 结构如下：

```json
{
  "format": "mp3",
  "sample_rate": 32000,
  "channels": 1
}
```

- `format`：音频容器或裸流格式，如 `mp3`、`wav`、`pcm`、`opus`、`ogg`、`flac`、`aac`、`m4a`、`alaw`、`mulaw` 等（具体取决于模型能力，可通过 `/v1/audio/models` 的 `audio.formats` 与 `audio.format_rules` 查询）。
- `sample_rate`：采样率（Hz），如 `8000`、`16000`、`24000`、`32000`、`44100`、`48000`。省略或传 `0` 时使用该模型/格式默认值。
- `channels`：声道数，通常为 `1`（单声道）或 `2`（立体声）。省略或传 `0` 时使用默认值。

---

## 2. 健康检查

### 2.1 `GET /healthz`

检查业务面 HTTP 服务存活状态。**无需鉴权**。

- **响应**：`200 OK`（空响应体）

---

## 3. 模型与音色发现

### 3.1 `GET /v1/models`

返回当前 API Key 有权访问的已启用模型及模型路由的精简清单（兼容 OpenAI `/v1/models` 列表结构）。

- **所需 Scope**：至少具备 `tts`、`asr`、`voice:clone` 或 `voice:design` 之一，结果按当前 Key 的 `scopes` 与 `allowed_models` 自动过滤。

#### 响应示例 (`200 OK`)

```json
{
  "object": "list",
  "data": [
    {
      "id": "minimax/speech-2.8-hd",
      "object": "model",
      "owned_by": "minimax",
      "type": "tts"
    },
    {
      "id": "openai/whisper-1",
      "object": "model",
      "owned_by": "openai",
      "type": "asr"
    },
    {
      "id": "tts-cn-default",
      "object": "model",
      "owned_by": "route",
      "type": "tts"
    }
  ]
}
```

---

### 3.2 `GET /v1/audio/models`

返回完整的自描述模型与路由能力元数据，包括支持模式、音频规格、支持语种、输入格式、通用参数与私有参数 Schema、默认音色及音色克隆/设计能力。

#### 查询参数

| 参数 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `type` | `string` | 否 | 按能力类型筛选，仅支持 `tts` 或 `asr` |

#### 响应字段说明 (`200 OK`)

顶层结构：

| 字段 | 类型 | 说明 |
| :--- | :--- | :--- |
| `snapshot_version` | `integer` | 当前运行时只读快照版本号 |
| `data` | `array` | 模型或路由元数据列表 |

`data[]` 元素核心字段（具体模型条目）：

| 字段 | 类型 | 说明 |
| :--- | :--- | :--- |
| `id` | `string` | 对外调用使用的模型公共 ID（或路由 ID） |
| `model_id` | `string` | 底层供应商原始模型 ID |
| `provider` | `string` | 供应商实例 ID（路由条目固定为 `"route"`） |
| `provider_name` | `string` | 供应商展示名称 |
| `driver` | `string` | 驱动 ID（路由条目固定为 `"route"`） |
| `type` | `string` | `"tts"` 或 `"asr"` |
| `display_name` | `string` | 展示名称 |
| `description` | `string` | 模型/路由描述 |
| `modes` | `string[]` | 支持的调用模式：TTS 为 `sync` / `stream` / `duplex`；ASR 为 `file` / `realtime` |
| `auth_modes` | `string[]` | 支持的上游鉴权模式（如有声明） |
| `audio` | `object` | 音频能力规格：`formats`、`sample_rates`、`channels`、`format_rules`、`default` |
| `languages` | `string[]` | 支持的语种列表 |
| `input_formats` | `string[]` | TTS 支持的输入文本格式（如 `["text", "ssml"]`）；ASR 支持的输入音频格式 |
| `max_audio_ms` | `integer` | 单次最大音频时长限制（毫秒） |
| `max_realtime_audio_ms` | `integer` | 实时流式识别单会话最大音频时长限制（毫秒，若大于 0 时返回） |
| `params` | `object` | 支持的通用顶层参数 Schema（如 `speed`、`instructions`、`language`、`timestamps`、`diarize`） |
| `extra_params` | `object` | 支持的供应商私有参数 Schema（对应请求中的 `extra`） |
| `allow_unknown_extra` | `boolean` | 是否允许透传未在 `extra_params` 中声明的私有参数 |
| `default_voice` | `string` | 默认音色 ID |
| `recommended` | `boolean` | 是否为推荐/主力模型 |
| `voice_count` | `integer` | 当前已启用的可用音色数量 |
| `voice_capabilities` | `object` | 可选，音色能力声明（`preset`、`clone`、`design`、`voice_id_mode`、`clone_formats`、`max_clone_bytes`） |
| `status` | `string` | 可选，非 `"active"` 时返回（如 `"deprecated"` / `"retired"`） |
| `sunset_at` | `string` | 可选，预计下线日期（ISO 日期） |
| `replaced_by` | `string` | 可选，建议替换的新模型 ID |

当条目为**模型路由**时，额外包含：

| 字段 | 类型 | 说明 |
| :--- | :--- | :--- |
| `is_route` | `boolean` | 固定为 `true` |
| `extra_driver` | `string` | 主目标对应的驱动 ID |
| `strategy` | `string` | 调度策略：`failover` / `weight` / `lowest_ttfa` |
| `pinned_target` | `string` | 手动锁定的目标（`provider_id/model_id`，未锁定时为空） |
| `rules_count` | `integer` | 条件路由规则条数 |
| `on_unsupported_param` | `string` | 路由对目标不支持参数的处理策略：`ignore` / `error` |
| `targets` | `array` | 路由目标列表（含 `model`、`provider`、`driver`、`model_id`、`modes`、`weight`，以及可选 `account_id`、`voice_id`） |

#### 响应示例 (`200 OK`)

```json
{
  "snapshot_version": 12,
  "data": [
    {
      "id": "minimax/speech-2.8-hd",
      "model_id": "speech-2.8-hd",
      "provider": "minimax",
      "provider_name": "MiniMax",
      "driver": "minimax",
      "type": "tts",
      "display_name": "Speech 2.8 HD",
      "description": "MiniMax 高清语音合成",
      "modes": ["sync", "stream", "duplex"],
      "audio": {
        "formats": ["mp3", "pcm", "wav", "flac"],
        "sample_rates": [16000, 24000, 32000, 44100],
        "channels": [1],
        "default": {"format": "mp3", "sample_rate": 32000, "channels": 1}
      },
      "languages": ["zh", "en", "ja"],
      "input_formats": ["text"],
      "params": {
        "speed": {"type": "number", "label": "语速", "min": 0.5, "max": 2.0, "default": 1.0}
      },
      "extra_params": {
        "emotion": {"type": "string", "label": "情绪", "enum": ["happy", "sad", "angry", "neutral"]}
      },
      "allow_unknown_extra": true,
      "default_voice": "male-qn-qingse",
      "recommended": true,
      "voice_count": 18
    }
  ]
}
```

---

### 3.3 `GET /v1/audio/voices`

查询指定 TTS 模型（或 TTS 路由）下当前已启用的音色列表、音色来源与状态、默认音色及音色级参数覆写信息。

- **所需 Scope**：`tts`、`voice:clone` 或 `voice:design` 之一，且目标模型/路由在 API Key 白名单内。

#### 查询参数

| 参数 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `model` | `string` | **是** | TTS 模型公共 ID 或 TTS 路由 ID |
| `language` | `string` | 否 | 按语种过滤（忽略大小写；未声明 `languages` 的音色保留） |
| `source` | `string` | 否 | 按 `category` 来源过滤（如 `preset`、`clone`、`design`，忽略大小写） |

#### 响应示例 (`200 OK`)

```json
{
  "model": "minimax/speech-2.8-hd",
  "default_voice": "male-qn-qingse",
  "voice_policy": "selected",
  "modes": ["sync", "stream", "duplex"],
  "input_formats": ["text"],
  "audio": {
    "formats": ["mp3", "pcm", "wav", "flac"],
    "sample_rates": [16000, 24000, 32000, 44100],
    "channels": [1],
    "default": {"format": "mp3", "sample_rate": 32000, "channels": 1}
  },
  "params": {},
  "extra_params": {},
  "allow_unknown_extra": true,
  "snapshot_version": 12,
  "data": [
    {
      "id": "male-qn-qingse",
      "display_name": "青涩青年音色",
      "languages": ["zh"],
      "gender": "male",
      "category": "preset",
      "status": "ready",
      "tags": ["youth", "clear"],
      "is_default": true,
      "param_overrides": {
        "extra_params": {
          "emotion": {"type": "string", "enum": ["happy", "neutral"]}
        }
      }
    },
    {
      "id": "custom_voice_01",
      "display_name": "我的复刻音色",
      "languages": ["zh"],
      "category": "clone",
      "status": "ready",
      "is_default": false,
      "managed": true,
      "created_by_me": true,
      "preview_url": "https://..."
    }
  ]
}
```

- `voice_policy`：音色策略（例如 `"all"` 允许透传未显式勾选的供应商音色 ID；非 `"all"` 时仅允许使用已启用音色）。
- `managed` / `created_by_me`：仅对通过网关创建的托管音色（复刻/设计）返回。

---

## 4. 音色生命周期管理

以下接口用于**持久音色资产**（`voice_capabilities.clone == "asset"` 或 `voice_capabilities.design == "asset"`）的创建、状态轮询与删除。

> **限制说明**：音色复刻与设计必须指定具体的模型公共 ID，**不支持传入模型路由 ID**。若目标模型仅支持无状态直传复刻/设计（`inline`），请直接调用 `POST /v1/audio/speech`。

### 4.1 `POST /v1/audio/voices/clone`

上传参考音频或提供音频 URL / Base64，为指定模型创建一个复刻音色。

- **所需 Scope**：`voice:clone`（且模型在白名单内，未超 `max_voices` 上限）。
- **请求体格式**：支持 `multipart/form-data`（表单大小上限 `20 MiB` 音频）或 `application/json`（请求体上限 `32 MiB`）。

#### 请求参数

| 字段 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `model` | `string` | **是** | 目标 TTS 模型公共 ID |
| `file` | `binary` | 条件必填 | 参考音频文件（仅 `multipart/form-data`） |
| `audio_base64` | `string` | 条件必填 | 参考音频 Base64 或 `data:audio/...;base64,...`（仅 `application/json`） |
| `audio_url` | `string` | 条件必填 | 参考音频 HTTP/HTTPS URL。`file`、`audio_base64`、`audio_url` 至少提供一项 |
| `voice_id` | `string` | 否 | 自定义音色 ID 或供应商预分配槽位 ID（是否必填取决于模型 `voice_capabilities.voice_id_mode`） |
| `name` | `string` | 否 | 音色展示名称 |
| `filename` | `string` | 否 | 文件名提示（JSON 模式用于推断格式） |
| `audio_format` | `string` | 否 | 音频格式（如 `wav`、`mp3`、`m4a`），省略时按文件名/Data URL/字节头自动探测，兜底为 `wav` |
| `prompt_text` | `string` | 否 | 参考音频对应的文本内容（部分供应商要求或用于提升复刻质量） |
| `preview_text` | `string` | 否 | 试听合成文本（部分供应商用于同时生成试听音频，计入 TTS 字符配额） |
| `language` | `string` | 否 | 目标语种 |
| `extra` | `object` / `string` | 否 | 供应商私有参数（`multipart/form-data` 中为 JSON 字符串） |

#### 响应状态码与示例

- 音色立即就绪返回 `200 OK`；需要异步训练返回 `202 Accepted`（`status: "training"`）。

```json
{
  "id": "vc_8f9a1b2c3d4e",
  "voice_id": "clone_alice_01",
  "name": "Alice",
  "model": "minimax/speech-2.8-hd",
  "provider": "minimax",
  "source": "clone",
  "status": "ready",
  "model_scoped": false,
  "languages": ["zh"],
  "created_at": "2026-12-22T07:10:00Z",
  "preview_format": "mp3",
  "preview_url": "https://...",
  "preview_audio": "<base64-encoded-audio-if-returned>"
}
```

---

### 4.2 `POST /v1/audio/voices/design`

通过自然语言音色描述（Prompt）与试听文本设计一个全新音色。

- **所需 Scope**：`voice:design`（且模型在白名单内，未超 `max_voices` 上限）。
- **Content-Type**：`application/json`

#### 请求参数

| 字段 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `model` | `string` | **是** | 目标 TTS 模型公共 ID |
| `prompt` | `string` | **是** | 期望的音色特征描述（如性别、年龄、音色质感、情绪风格） |
| `preview_text` | `string` | **是** | 用于生成试听音频的文本（计入 TTS 字符配额） |
| `voice_id` | `string` | 否 | 自定义音色 ID |
| `name` | `string` | 否 | 音色展示名称 |
| `language` | `string` | 否 | 目标语种 |
| `extra` | `object` | 否 | 供应商私有参数 |

#### 响应状态码与示例

- 同步完成返回 `200 OK`；异步训练返回 `202 Accepted`。响应结构同 [`POST /v1/audio/voices/clone`](#41-post-v1audiovoicesclone)，其中 `"source": "design"`，且包含 `"prompt"` 与 `"preview_text"` 字段。

---

### 4.3 `GET /v1/audio/voices/{voice_id}`

查询通过网关创建的托管音色当前状态（对于 `status == "training"` 的音色会自动向供应商拉取最新状态并同步更新网关快照）。

- **所需 Scope**：`tts`、`voice:clone` 或 `voice:design` 之一，且目标模型在白名单内。

#### 路径与查询参数

| 参数 | 位置 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `voice_id` | Path | **是** | 音色 ID（含特殊字符需 URL 编码） |
| `model` | Query | **是** | 所属 TTS 模型公共 ID |
| `refresh` | Query | 否 | 设为 `true` 或 `1` 时强制向供应商刷新最新状态（即便当前已是 `ready`） |

#### 响应示例 (`200 OK`)

结构同音色创建响应，并额外包含 `"created_by_me": true|false`（标识是否为当前 API Key 所创建）。

---

### 4.4 `DELETE /v1/audio/voices/{voice_id}`

删除指定托管音色（同步调用上游供应商删除并清理网关记录）。

- **所需 Scope**：复刻音色需 `voice:clone`，设计音色需 `voice:design`，且**仅允许创建该音色的 API Key 本身删除**。

#### 路径与查询参数

| 参数 | 位置 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `voice_id` | Path | **是** | 音色 ID |
| `model` | Query | **是** | 所属 TTS 模型公共 ID |

#### 响应示例 (`200 OK`)

```json
{
  "deleted": true,
  "id": "vc_8f9a1b2c3d4e",
  "voice_id": "clone_alice_01",
  "model": "minimax/speech-2.8-hd"
}
```

---

## 5. HTTP 语音合成与识别

### 5.1 `POST /v1/audio/speech`

将文本（或 SSML）合成为语音，支持**单向流式二进制响应（`stream=true`）**与**整包同步响应（`stream=false`）**，支持原生二进制音频或 JSON Base64 返回，并可选开启网关媒体转码。

- **所需 Scope**：通常为 `tts`；无状态 `inline` 复刻/设计模型对应需要 `voice:clone` / `voice:design`。
- **Content-Type**：`application/json`（请求体上限 `16 MiB`）。

#### 请求参数

| 字段 | 类型 | 必填 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| `model` | `string` | **是** | - | TTS 模型公共 ID 或 TTS 路由 ID |
| `input` | `string` | **是*** | - | 待合成的文本或 SSML 内容（\*仅当启用且支持 `extra.optimize_text_preview=true` 时允许为空） |
| `voice` | `string` | 否 | 模型/路由默认音色 | 目标音色 ID |
| `input_format` | `string` | 否 | `"text"` | 输入格式，如 `"text"` 或 `"ssml"`（须在模型 `input_formats` 支持范围内） |
| `stream` | `boolean` | 否 | 见说明 | 是否启用 HTTP 分块流式返回。未显式传入且 `encoding="binary"` 时，若目标模型支持 `stream` 则默认开启流式，否则回退为 `sync` |
| `encoding` | `string` | 否 | `"binary"` | 响应编码：`binary`（直接返回音频二进制流）或 `json`（返回包含 Base64 音频的 JSON；**不可与 `stream=true` 同时使用**） |
| `audio` | `object` | 否 | 模型默认规格 | 期望输出音频格式：`{"format": "mp3", "sample_rate": 32000, "channels": 1}` |
| `speed` | `number` | 否 | 模型默认语速 | 语速倍率（需模型在 `params.speed` 中声明支持） |
| `language` | `string` | 否 | - | 合成语种（需模型在 `params.language` 中声明支持） |
| `instructions` | `string` | 否 | - | 语音风格/情感指令（需模型在 `params.instructions` 中声明支持） |
| `allow_transcoding` | `boolean` | 否 | `false` | 当请求的 `audio` 格式/采样率/声道不被模型原生支持时，是否允许网关自动转码为目标格式 |
| `extra` | `object` | 否 | `{}` | 供应商私有参数（路由调用时需按驱动名作命名空间隔离） |

#### 响应形式

1. **`encoding="binary"`（默认）**：
   - 响应头：`Content-Type` 为对应音频 MIME（如 `audio/mpeg`、`audio/wav`、`audio/ogg`、`audio/flac`、`audio/aac`、`audio/mp4`、`audio/pcm` 等），`Cache-Control: no-store`，并附带 `X-Voice-*` 响应头。
   - 响应体：原始音频字节流。
   - 非流式（`sync`）模式下额外返回 `Content-Length`；单次同步合成音频上限为 `48 MiB`，超出时返回 `502 AUDIO_TOO_LARGE` 并提示改用 `stream=true`。

2. **`encoding="json"`（仅 `stream=false` 或未传 `stream`）**：
   ```json
   {
     "model": "minimax/speech-2.8-hd",
     "provider": "minimax",
     "voice": "male-qn-qingse",
     "mode": "sync",
     "content_type": "audio/mpeg",
     "audio_format": {
       "format": "mp3",
       "sample_rate": 32000,
       "channels": 1
     },
     "ttfa_ms": 215,
     "audio": "<base64-encoded-audio>"
   }
   ```

#### 请求示例 (`curl`)

```bash
curl -sS -X POST http://127.0.0.1:8080/v1/audio/speech \
  -H "Authorization: Bearer sk-dolphin-YOUR_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "minimax/speech-2.8-hd",
    "voice": "male-qn-qingse",
    "input": "你好，欢迎使用 Dolphin 语音网关！",
    "stream": true,
    "audio": {"format": "mp3", "sample_rate": 32000, "channels": 1},
    "extra": {"emotion": "happy"}
  }' \
  --output output.mp3
```

---

### 5.2 `POST /v1/audio/transcriptions`

上传整段音频文件进行语音识别（ASR），固定返回统一结构化 JSON。

- **所需 Scope**：`asr`
- **Content-Type**：`multipart/form-data`
- **文件与时长限制**：默认最大文件 `32 MiB`（`limits.max_file_mib`），默认最大音频时长 `600` 秒（`limits.max_audio_sec`），同时受具体模型的 `max_audio_ms` 约束。
- **严格字段白名单**：仅允许下表中的表单字段，传入任何未列出的表单字段或非 `file` 文件字段均会直接返回 `400 INVALID_PARAMETER`。

#### 表单字段

| 字段 | 类型 | 必填 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| `model` | `string` | **是** | - | ASR 模型公共 ID 或 ASR 路由 ID |
| `file` | `binary` | **是** | - | 音频文件（支持常见容器格式如 `wav`、`mp3`、`m4a`、`ogg`/`opus`、`flac`、`webm` 等；裸流 `.pcm`/`.alaw`/`.mulaw` 按模型默认采样率单声道解析） |
| `language` | `string` | 否 | - | 音频语种提示（需模型支持 `params.language`） |
| `prompt` | `string` | 否 | - | 识别热词/上下文提示词（需模型支持 `params.prompt`） |
| `timestamps` | `string` | 否 | `"none"` | 时间戳粒度：`none`、`segment`、`word`（非 `none` 时需模型支持 `params.timestamps`） |
| `diarize` | `boolean` | 否 | `false` | 是否开启说话人分离（传 `true`/`1` 或 `false`/`0`；开启时需模型支持 `params.diarize`） |
| `extra` | `string` | 否 | - | JSON 格式字符串的供应商私有参数 |

#### 响应示例 (`200 OK`)

```json
{
  "model": "openai/whisper-1",
  "provider": "openai",
  "text": "你好，欢迎使用 Dolphin 语音网关。",
  "language": "zh",
  "duration_ms": 3420,
  "segments": [
    {
      "start_ms": 0,
      "end_ms": 3420,
      "text": "你好，欢迎使用 Dolphin 语音网关。",
      "speaker": "S1"
    }
  ],
  "words": [
    {
      "start_ms": 120,
      "end_ms": 480,
      "word": "你好",
      "speaker": "S1"
    }
  ]
}
```

- `language`、`duration_ms`、`segments`、`words`、`extra` 仅在非空/有效时返回；`speaker` 仅在模型支持并返回说话人标识时出现。

---

## 6. WebSocket v2 实时语音接口

Dolphin WebSocket v2 采用**控制面 JSON 文本帧 + 音频面纯二进制帧（无 Base64 封装）**设计，避免 JSON 编解码与体积膨胀开销。

- **读取上限**：单条控制帧最大 `2 MiB`。
- **握手首帧超时**：建立连接后须在 **15 秒**内发送合法的 JSON `start` 首帧，否则服务端返回错误并关闭连接。
- **不支持未知字段**：所有客户端上行 JSON 帧均启用严格字段校验，传入未定义字段将返回错误。

---

### 6.1 `WS /v1/audio/speech/stream`

支持两种流式合成模式：
- **`mode: "stream"`（单向流式）**：客户端在 `start` 帧一次性给出完整 `input`，服务端流式推回纯二进制音频帧。若目标驱动无原生 WS 接口但声明支持 `stream`，网关会自动通过 HTTP 流式合成桥接。
- **`mode: "duplex"`（全双工分段流式）**：适用于 LLM 边生成边播报场景；客户端可在连接建立后持续发送多个 `text` 文本片段与 `flush` / `finish` 控制帧，服务端实时推送音频二进制帧与可选词级/句级对齐事件。**`duplex` 模式不会降级为单向 HTTP 合成。**

#### 第 1 步：客户端发送 `start` 首帧（文本 JSON）

```json
{
  "type": "start",
  "model": "minimax/speech-2.8-hd",
  "voice": "male-qn-qingse",
  "mode": "duplex",
  "input": "",
  "input_format": "text",
  "audio": {
    "format": "pcm",
    "sample_rate": 24000,
    "channels": 1
  },
  "speed": 1.0,
  "language": "zh",
  "instructions": "",
  "extra": {}
}
```

- `type`（必填）：固定 `"start"`
- `model`（必填）：TTS 模型公共 ID 或 TTS 路由 ID
- `mode`（可选）：`"stream"` 或 `"duplex"`；省略时若 `input` 非空则为 `"stream"`，否则为 `"duplex"`
- `input`：`mode="stream"` 时**必填**；`mode="duplex"` 时可为空或携带首段文本

#### 第 2 步：服务端回复 `ready` 帧（文本 JSON）

```json
{
  "type": "ready",
  "mode": "duplex",
  "model": "minimax/speech-2.8-hd",
  "provider": "minimax",
  "voice": "male-qn-qingse",
  "audio": {
    "format": "pcm",
    "sample_rate": 24000,
    "channels": 1
  }
}
```

（经由路由调度时，还会按需附带 `route`、`route_rule`、`ignored_params` 字段。）

#### 第 3 步：`duplex` 模式客户端上行控制帧（文本 JSON）

| `type` | 其他字段 | 说明 |
| :--- | :--- | :--- |
| `"text"` | `text`（非空字符串） | 追加一段待合成文本（逐帧扣减每日字符配额） |
| `"flush"` | 无 | 冲刷当前缓冲文本，促使上游尽快合成输出 |
| `"finish"` | 无 | 声明文本输入结束，等待剩余音频全部下发后自动结束会话 |
| `"cancel"` | 无 | 立即取消本次合成并断开会话 |

#### 第 4 步：服务端下行帧

1. **音频帧（Binary Message）**：纯音频二进制数据块（遵循 `ready.audio` 协商格式）。
2. **对齐事件帧（Text JSON，可选，视供应商能力）**：
   ```json
   {
     "type": "alignment",
     "text": "你好",
     "start_ms": 0,
     "end_ms": 320,
     "extra": {}
   }
   ```
3. **结束帧（Text JSON）**：
   ```json
   {
     "type": "done",
     "ttfa_ms": 128
   }
   ```
   随后服务端发送 WebSocket Normal Closure (`1000`) 关闭连接。

---

### 6.2 `WS /v1/audio/transcriptions/stream`

实时流式语音识别接口（`mode: "realtime"`）。客户端直接推送原始音频二进制帧，服务端实时推送 VAD 与中间/最终识别结果。

#### 第 1 步：客户端发送 `start` 首帧（文本 JSON）

```json
{
  "type": "start",
  "model": "aliyun/fun-asr-realtime",
  "mode": "realtime",
  "audio": {
    "format": "pcm",
    "sample_rate": 16000,
    "channels": 1
  },
  "language": "zh",
  "extra": {}
}
```

- `type`（必填）：固定 `"start"`
- `model`（必填）：支持 `realtime` 模式的 ASR 模型公共 ID 或 ASR 路由 ID
- `mode`（可选）：仅支持 `"realtime"`（可省略）
- `audio`（可选）：输入流音频规格；省略时使用模型默认音频规格（例如部分模型默认 `8000 Hz`）

#### 第 2 步：服务端回复 `ready` 帧（文本 JSON）

```json
{
  "type": "ready",
  "mode": "realtime",
  "model": "aliyun/fun-asr-realtime",
  "provider": "aliyun",
  "audio": {
    "format": "pcm",
    "sample_rate": 16000,
    "channels": 1
  }
}
```

#### 第 3 步：客户端上行音频与控制帧

- **音频数据（Binary Message）**：直接发送符合 `ready.audio` 协商规格的原始音频二进制帧（例如每 20ms~100ms 发送一帧 PCM 字节流）。网关实时按已发送时长扣减 ASR 每日配额并校验单会话最大时长限制。
- **控制帧（Text JSON）**：

  | `type` | 说明 |
  | :--- | :--- |
  | `"commit"` | 手动提交当前语音段（触发分句结算） |
  | `"finish"` | 结束音频输入，等待服务端输出最终结果并下发 `done` |
  | `"cancel"` | 立即取消识别会话并断开 |

#### 第 4 步：服务端下行事件帧（文本 JSON）

| `type` | 可选字段 | 说明 |
| :--- | :--- | :--- |
| `"vad_start"` | `segment_id`, `start_ms`, `extra` | 检测到语音开始 |
| `"vad_end"` | `segment_id`, `end_ms`, `extra` | 检测到语音结束 |
| `"partial"` | `segment_id`, `text`, `speaker`, `start_ms`, `end_ms`, `extra` | 实时中间识别结果（可能随上下文动态修正） |
| `"final"` | `segment_id`, `text`, `speaker`, `start_ms`, `end_ms`, `extra` | 已定稿的分句识别结果 |
| `"done"` | `duration_ms` | 全流程结束，随后服务端以 `1000` 关闭连接 |

```json
{
  "type": "final",
  "segment_id": "seg_1",
  "text": "今天天气怎么样",
  "start_ms": 320,
  "end_ms": 1840
}
```
```json
{
  "type": "done",
  "duration_ms": 2150
}
```
