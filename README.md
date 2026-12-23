# Dolphin

极简、高性能、插件化的统一语音（TTS / ASR）网关。

**核心体验原则**：选供应商（或挂载外部插件） → 添加账号 → 勾选模型与音色（支持原地试听） → 立即通过统一原生语音协议（HTTP & 纯二进制 WebSocket v2 同构 Schema）对外提供服务。

---

## 核心特性

- **极简 3 步开箱**：内置 9 大主流语音供应商（阿里云 DashScope、MiniMax、火山引擎豆包、腾讯云、百度、华为云、小米 MiMo、OpenAI、ElevenLabs）+ 零代码 `openai_compat` 通用驱动（Kokoro / Fish Speech / Faster-Whisper / Speaches / 各类中转站）。
- **零数据库热路径**：所有路由、密钥、模型、音色在变更时原子编译为内存只读快照（`<1ms`），单请求 HTTP `/v1/audio/speech` 网关开销 **~8.2 µs**，即使 SQLite 瞬时不可用也不影响在线语音流量。
- **服务实例与账号调度**。同一个驱动可以创建多个实例，实例之间独立管理连接、账号和模型。每个账号单独配置认证信息、优先级、最大并发与 RPM。优先级数值越小越优先，同级优先使用并发占比低的账号。遇到 `429` 自动冷却并切换。
- **语言无关外部插件生态（Voice Plugin Protocol v1）**：支持本地子进程（Unix Domain Socket，自动拉起与崩溃守护）和远程 HTTP/WS 微服务插件；内置零依赖 Python SDK（[`plugins/sdk-python/dolphin_plugin.py`](plugins/sdk-python/dolphin_plugin.py)）、TypeScript SDK（[`plugins/sdk-typescript/index.ts`](plugins/sdk-typescript/index.ts)）和可运行示例（[`plugins/examples/echo-python`](plugins/examples/echo-python)）。
- **数据与代码分离 + 私有参数治理**：各供应商预设模型、精选音色及自描述参数元数据独立维护在 [`catalog/`](catalog/) YAML 中（支持外部目录热重载）；私有参数支持按驱动命名空间隔离、核心字段防篡改保护、已知参数 422 精准报错以及未知未来参数直通透传。
- **一体化管理控制台**：
  1. `/admin/providers` & `/admin/plugins` — **供应商与外部插件**（账号管理、连接配置、模型开关、音色勾选与本地/远程插件生命周期管理）
  2. `/admin/routes` — **模型路由**（逻辑模型名、规则分流、加权负载均衡、一键锁流与路由模拟器）
  3. `/admin/playground` — **语音测试台**（零前置直连测试、动态参数表单、音色克隆/设计、实时麦克风转写、Python/TS/curl/WS 代码生成）
  4. `/admin/keys`、`/admin/usage` & `/admin/system` — **访问密钥、用量延迟与系统运维**（签发 API Key 与权限范围、并发/TTFA 监控、审计日志、目录/插件热重载）

---

## 快速开始

### 1. 构建并启动

```bash
make build
./bin/dolphin -config gateway.yaml
```

- **业务接口**：`http://127.0.0.1:8080`
- **管理控制台**：`http://127.0.0.1:8081/admin/`

首次访问控制台创建管理员账号（密码至少 12 位），进入「供应商与插件」，选择服务实例，添加账号并启用模型与音色。开发版使用新的账号表，已有旧库时请把 `storage.dsn` 指向新的 SQLite 文件。

### 2. 调用统一原生语音接口（HTTP / WebSocket v2）

```python
import httpx

headers = {"Authorization": "Bearer sk-dolphin-YOUR_API_KEY"}

# 单向流式语音合成（TTS），透传供应商私有参数
with httpx.stream(
    "POST",
    "http://127.0.0.1:8080/v1/audio/speech",
    headers=headers,
    json={
        "model": "minimax/speech-2.8-hd",
        "voice": "male-qn-qingse",
        "input": "你好，欢迎使用 Dolphin！",
        "stream": True,
        "encoding": "binary",
        "audio": {"format": "mp3", "sample_rate": 32000, "channels": 1},
        "extra": {"emotion": "happy", "pitch": 1},
    },
    timeout=60.0,
) as resp:
    resp.raise_for_status()
    with open("hello.mp3", "wb") as f:
        for chunk in resp.iter_bytes():
            f.write(chunk)

# 整文件语音识别（ASR），固定返回统一结构化 JSON
with open("hello.mp3", "rb") as f:
    res = httpx.post(
        "http://127.0.0.1:8080/v1/audio/transcriptions",
        headers=headers,
        data={"model": "openai/whisper-1", "timestamps": "segment"},
        files={"file": ("hello.mp3", f, "audio/mpeg")},
        timeout=120.0,
    )
res.raise_for_status()
print(res.json()["text"])
```

### 3. 发现可用模型、音色与支持参数

- `GET /v1/models` — 精简模型清单
- `GET /v1/audio/models` — 完整自描述能力元数据（含 `modes`、`audio`、`params`、`extra_params`、`default_voice`）
- `GET /v1/audio/voices?model=aliyun/cosyvoice-v3-plus` — 指定模型已启用的音色列表及 `param_overrides`
- `WS /v1/audio/speech/stream`（支持 `mode: "stream" | "duplex"`）& `WS /v1/audio/transcriptions/stream`（`mode: "realtime"`） — 纯二进制帧 WebSocket v2 流式接口

---

## 编写外部供应商插件

参考协议规范 [`plugins/PROTOCOL.md`](plugins/PROTOCOL.md) 与可运行示例 [`plugins/examples/echo-python/plugin.py`](plugins/examples/echo-python/plugin.py)。将包含 `plugin.yaml` 的目录放入 `gateway.yaml` 配置的 `plugins.dir`，在控制台点击「扫描本地插件」即可零编译热加载。

---

## 开发与验证

```bash
make check   # 运行 go vet、TypeScript 严格类型检查、全量单测（含架构守护测试）与完整构建
make test    # 运行全量 Go (-race) + 前端 Vitest 单测
make bench   # 运行 HTTP/WS 热路径基准测试
make e2e     # 构建并在无头 Chromium 中跑完整端到端验收
```
