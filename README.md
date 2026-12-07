# Voice Gateway v3

极简、高性能、插件化的统一语音（TTS / ASR）网关。

**核心体验原则**：选厂商（或挂载外部插件） → 粘贴密钥 → 勾选模型与音色（支持原地试听） → 立即通过标准 OpenAI Audio 协议与纯二进制 WebSocket v2 对外提供服务。

---

## 核心特性

- **极简 3 步开箱**：内置 8 大主流语音厂商（阿里云 DashScope、MiniMax、火山引擎豆包、腾讯云、百度、华为云、小米 MiMo、OpenAI）+ 零代码 `openai_compat` 通用驱动（Kokoro / Fish Speech / Faster-Whisper / Speaches / 各类中转站）。
- **零数据库热路径**：所有路由、密钥、模型、音色在变更时原子编译为内存只读快照（`<1ms`），单请求 HTTP `/v1/audio/speech` 网关开销 **~8.2 µs**，即使 SQLite 瞬时不可用也不影响在线语音流量。
- **厂商多 Key 容灾池**：每个厂商卡片内置多 Key 池，遇 `429` 自动冷却并无缝切到备用密钥，结合熔断器与 EWMA 首包延迟（TTFA）调度，零音色漂移。
- **语言无关外部插件生态（Voice Plugin Protocol v1）**：支持本地子进程（Unix Domain Socket，自动拉起与崩溃守护）和远程 HTTP/WS 微服务插件；内置零依赖 Python SDK（[`plugins/sdk-python/vg_plugin.py`](plugins/sdk-python/vg_plugin.py)）、TypeScript SDK（[`plugins/sdk-typescript/index.ts`](plugins/sdk-typescript/index.ts)）和可运行示例（[`plugins/examples/echo-python`](plugins/examples/echo-python)）。
- **数据与代码分离 + 私有参数治理**：各厂商预设模型、精选音色及自描述参数元数据独立维护在 [`catalog/`](catalog/) YAML 中（支持外部目录热重载）；私有参数支持 `驱动默认 < 模型 default_extra < 请求 extra` 三层合并、核心字段防篡改保护、已知参数 422 精准报错以及未知未来参数直通透传。
- **极简 3 页控制台**：
  1. `/admin/providers` — **厂商与插件**（连接配置、多 Key 池、模型开关、音色勾选与原地试听）
  2. `/admin/playground` — **语音测试台**（零前置直连测试、动态参数表单、实时麦克风转写、Python/TS/curl/WS 实时代码生成）
  3. `/admin/keys` — **密钥与用量**（1 步签发 API Key、用量与 TTFA 统计、可选跨厂商容灾别名、目录/插件热重载）

---

## 快速开始

### 1. 构建并启动

```bash
make build
./bin/voice-gateway -config gateway.yaml
```

- **业务接口**：`http://127.0.0.1:8080`
- **管理控制台**：`http://127.0.0.1:8081/admin/`

首次访问控制台创建管理员账号（密码至少 12 位），即可直接在首页粘贴厂商密钥并勾选模型与音色。

### 2. 使用 OpenAI Python SDK 调用（标准超集）

```python
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8080/v1", api_key="vg_YOUR_API_KEY")

# 流式语音合成（TTS），透传厂商私有参数
with client.audio.speech.with_streaming_response.create(
    model="minimax/speech-2.8-hd",
    voice="male-qn-qingse",
    input="你好，欢迎使用 Voice Gateway v3！",
    response_format="mp3",
    extra_body={"extra": {"emotion": "happy", "pitch": 1}},
) as resp:
    resp.stream_to_file("hello.mp3")

# 语音识别（ASR）
with open("hello.mp3", "rb") as f:
    res = client.audio.transcriptions.create(
        model="openai/whisper-1",
        file=f,
        response_format="verbose_json",
    )
print(res.text)
```

### 3. 发现可用模型、音色与支持参数

- `GET /v1/models` — OpenAI 标准模型列表
- `GET /v1/audio/models` — 完整自描述能力元数据（含 `modes`、`audio`、`params`、`extra_params`、`default_voice`）
- `GET /v1/audio/voices?model=aliyun/cosyvoice-v3-plus` — 指定模型已启用的音色列表及 `param_overrides`
- `WS /v1/audio/speech/stream` & `WS /v1/audio/transcriptions/stream` — 纯二进制帧 WebSocket v2 流式接口

---

## 编写外部供应商插件

参考协议规范 [`plugins/PROTOCOL.md`](plugins/PROTOCOL.md) 与可运行示例 [`plugins/examples/echo-python/plugin.py`](plugins/examples/echo-python/plugin.py)。将包含 `plugin.yaml` 的目录放入 `gateway.yaml` 配置的 `plugins.dir`，在控制台点击「扫描本地插件」即可零编译热加载。

---

## 开发与验证

```bash
make test    # 运行全量 Go (-race) + 前端 Vitest 单测
make bench   # 运行热路径与纯 Go 音频处理基准测试
make e2e     # 构建并在无头 Chromium 中跑完整端到端验收
```
