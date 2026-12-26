# 新供应商调研报告模板与核查清单

> 调研时逐节填写以下内容。每一节末尾必须附查阅的**官方文档 URL**；文档未说明或存在矛盾的条目必须标注「文档未提及 / 待实测确认」，严禁猜测。

---

## 0. 接入路径初判
- **OpenAI 兼容性**：TTS（`/v1/audio/speech`）与 ASR（`/v1/audio/transcriptions`）是否与 OpenAI 原生协议兼容？
- **协议差异**：若部分兼容，列出全部字段/响应差异；若不兼容，概述原生通信方式（REST / SSE / NDJSON / WebSocket / 二进制帧）。
- **接入建议**：推荐使用 `openai_compat` / 内置 Go 驱动 / 外部插件，并简述理由。

## 1. 基础信息、地域与端点（→ `driver.Manifest`）
- **建议 `id`**（小写字母/数字）、**`name`**（中文/品牌名）、**`homepage`**（官网与控制台地址）。
- **`endpoint_mode`**：`fixed` / `optional` / `required`。
- **地域表（`regions`）**：

| Region ID | 展示名称 | HTTP Base URL | WS Base URL | 限制说明（如仅 TTS / 仅特定模型） |
| :--- | :--- | :--- | :--- | :--- |

## 2. 鉴权方式与凭证探活（→ `ConfigSchema` / `AuthChecker` / `HealthChecker`）
- **鉴权方式列表**：每种方式所需的 Header / Query / 签名算法说明。
- **配置字段表**：

| key | scope (`provider` / `account`) | label | type | secret | required | default / hint |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |

- **多鉴权差异**：不同模型是否强制要求不同 `auth_modes`？
- **短期 Token 机制**（如 OAuth / IAM）：换取端点、有效期、是否需缓存与提前刷新（`upstream.TokenManager`）。
- **探活接口（`HealthCheck`）**：推荐的轻量只读端点、请求方式与成功判定规则。

## 3. 模型清单与能力矩阵（→ `catalog/<vendor>.yaml` `models`）
列出全部在售/推荐语音模型及已宣布弃用的常见模型：

| model `id` | `display_name` | `operation` (`tts`/`asr`) | `recommended` | `status` / `sunset_at` / `replaced_by` | `modes` | `regions` / `auth_modes` / `protocol` / `endpoint` |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |

逐模型补充硬性限制：
- **TTS**：`input_formats`（`text` / `ssml`）、单次文本字符上限、并发/速率说明。
- **ASR**：`input_formats`、支持语种 `languages`、`max_audio_ms`、`max_realtime_audio_ms`、单文件字节上限。

## 4. 音频格式与编解码约束（→ `AudioSpec`）
按模型或同规格模型组整理：
- `formats`、`sample_rates`、`channels`、`default`（TTS 必须明确 `format` + `sample_rate` + `channels`）。
- **`format_rules` 特例**：哪些格式限定特定 `sample_rates`、`default_sample_rate`、`channels` 或仅允许特定 `modes`。
- **编码与载荷细节**：
  - PCM 位深、字节序、有符号性（如 16-bit signed LE）；
  - WAV 流是否带头或每片带头；
  - 返回为原始二进制音频，还是 JSON/SSE 中的 Base64 / Hex 字符串。

## 5. 参数映射与私有参数表（→ `params` & `extra_params`）

### 5.1 标准顶层参数映射（`params`）
- **TTS**：`speed`（取值范围、默认值及与上游字段的换算公式）、`language`（语种码规范）、`instructions`（长度限制与上游字段路径）。
- **ASR**：`language`、`prompt`（长度/token 限制）、`timestamps`（`none` / `segment` / `word`）、`diarize`（布尔值及前置要求）。

### 5.2 供应商私有参数（`extra_params`）
> 注意：Dolphin 严格限制 `type: object` 最多 1 层 `properties`；超过 1 层嵌套请标记为 `json` 并附示例。

| 参数名 | 上游字段路径 | 类型 | min / max / enum | default | 生效条件 / 互斥说明 |
| :--- | :--- | :--- | :--- | :--- | :--- |

### 5.3 核心保留字段清单（`ApplyExtraBase`）
列出禁止被用户 `extra` 覆盖的核心协议字段（如 `model`、`voice`、`text`、`input`、`stream`、鉴权/格式字段等）。

## 6. 音色体系与音色定制（→ `voices` & `VoiceCapabilities`）
- **动态音色拉取（`DynamicVoices` / `supports_voice_discovery`）**：是否有查询 API？给出端点、分页、过滤参数、返回字段及是否按模型区分。
- **静态预置音色表**：按模型整理系统音色（音色极多时完整列出主力模型精选音色并附官方全量表链接）：
  - 字段：`id`、`name`、`languages`、`gender`、`category`、`tags`、官方 `https://` 试听链接 `preview_url`（无则留空）。
  - **单音色级参数覆盖（`param_overrides`）**：标注仅限特定音色生效或强制覆盖的 `params` / `extra_params`（如方言、情绪子集）。
- **音色克隆（`clone`）与音色设计（`design`）**：
  - 能力模式：`""` / `"asset"`（创建资产复用 ID） / `"inline"`（单次合成内联）；
  - `voice_id_mode`：`"auto"` / `"optional"` / `"required"`（槽位制）；
  - 参考音频要求：`clone_formats`、`max_clone_bytes`、时长范围、是否支持 `audio_url`、是否需 `prompt_text`；
  - 资产管理接口：创建、状态查询（含状态枚举映射到 `ready` / `training` / `failed`）、删除的完整请求与响应 Schema。

## 7. 通信协议与完整报文规范
按实际支持的能力给出真实请求/响应样例与字段说明：
1. **TTS HTTP（`sync` & `stream`）**：Method、Path、Headers、Body；流式分片格式（raw / SSE / NDJSON）、结束判定、末包是否重复返回全量音频。
2. **TTS WebSocket（`duplex` / WS `stream`）**：握手 URL 与鉴权位置（Header vs Query）、建连/配置帧、文本输入帧、`flush`/`finish`/`cancel` 控制帧、下行音频/字幕（`alignment`）/结束（`done`）/错误帧的完整状态机。
3. **ASR HTTP（`file`）**：上传方式（multipart / JSON Base64 / URL / 异步提交+轮询）、返回字段到 `Transcript`（`text`、`language`、`duration_ms`、`segments`、`words`、`speaker`）的精确映射及时间戳单位（秒 vs 毫秒）。
4. **ASR WebSocket（`realtime`）**：建连与配置帧、上行二进制音频帧格式/采样率/推荐分片大小与发送节奏、`commit`/`finish` 控制帧、下行事件到 `ready` / `vad_start` / `vad_end` / `partial` / `final` / `done` 的映射。

## 8. 错误码、限流与前置条件（→ `UpstreamError`）
- **错误承载形式**：HTTP 状态码 + 错误体 JSON 结构；重点说明**是否存在 HTTP 200 但响应体返回非零业务错误码**。
- **错误码映射表**：
  - `401`：鉴权失败 / Key 无效 / 过期
  - `422`：参数非法 / 模型或音色不支持 / 文本超长
  - `429`：限流 / 并发上限 / 欠费或配额不足（说明是否返回 `Retry-After`）
  - `503` / `504`：队列繁忙 / 上游超时（可重试）
- **控制台前置条件与已知坑点**：需单独开通的产品/资源包、白名单、企业认证、地域隔离、计费粒度等。

---

## 9. 待实测确认清单
逐条列出文档未明确、需通过真实账号验证的细节（例如：未知 `extra` 参数是否会导致上游 400、WS 空闲断连时间、流式首包延迟与分片规则、试听链接是否需要鉴权等）。

## 10. `catalog/<vendor>.yaml` 草案骨架
基于已核实的信息，给出主力模型的 `VendorCatalog` YAML 草案片段（未知字段用 `# TODO:` 注释标出，不得杜撰）。
