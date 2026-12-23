# Dolphin 插件体系架构设计

本文档定义 Dolphin 的长期插件体系边界、数据模型、协议演进与请求管道切点。目标是让插件从单一的「供应商驱动扩展」平滑演进为「供应商驱动 + 同步控制面中间件 + 异步旁路钩子」的统一扩展架构，同时严格保护语音网关的低延迟（TTFA）与音频二进制热路径。

---

### 1. 核心原则

1. **语言无关的统一插件底座**：语音生态（CosyVoice、GPT-SoVITS、Fish Speech、FunASR、Whisper 等）高度依赖 Python/PyTorch，驱动、中间件与异步钩子统一运行在 UDS 本地子进程 + 远程 HTTP(S)/WS 协议之上，不绑定特定脚本语言。
2. **音频二进制热路径零插件侵入**：TTS 输出与 ASR 输入的原始音频流、采样率/编码转换由 Go 原生 `internal/media` 处理，插件中间件**只读写控制面文本与结构化元数据**，绝不逐包拦截音频字节流。
3. **故障隔离与安全降级**：
   - 同步中间件严格受 `timeout_ms` 超时预算与 **`fail_policy`**（`open` 降级放行 / `closed` 拒单）约束；
   - 异步钩子走有界队列（容量 1024），满载时丢弃并记录告警与丢弃计数，绝不反压主业务链路。
4. **可扩展运行形态**：当前已完整落地 `process`（本地 UDS）与 `remote`（远程 HTTP/WS）；未来如有极低延迟内嵌脚本需求，可在同一 Go 管道接口下扩展 `transport = "script"`，无需改动表结构与请求主链路。

---

## 2. 正交分类模型

插件由三个相互独立的维度描述，不再把运行形态（`process`/`remote`）与能力角色混为一谈：

| 维度 | 取值 | 说明 |
| :--- | :--- | :--- |
| **`roles`**（能力角色，数组） | `driver` / `middleware` / `hook` | 插件提供哪些扩展能力。缺省为 `["driver"]`；单个插件可声明多个角色。 |
| **`transport`**（运行形态） | `process` / `remote` / *(预留 `script`)* | 本地 UDS 子进程 / 远程 HTTP(S)+WS 微服务 / *(未来进程内轻量脚本沙箱，仅用于低延迟 `middleware`)*。 |
| **`source`**（安装来源） | `dir` / `config` / `ui` | 插件目录扫描 / `gateway.yaml` 静态声明 / 管理台动态挂载。 |

### 各角色职责边界

- **`driver`（供应商驱动）**：实现 `/tts`、`/asr`、`WS /stream` 等端点，注册为 `driver.Registry` 中的供应商驱动模板。不含 `driver` 角色的插件不会进入供应商驱动列表。
- **`middleware`（同步控制面中间件）**：实现 `POST /middleware/before-route` 和/或 `POST /middleware/after-asr`，按 `priority` 升序串行执行，支持 `continue` / `modify` / `reject`（未实现的切点返回 `404` 自动跳过）。
- **`hook`（异步旁路钩子）**：实现 `POST /hook/event`，通过有界异步队列接收只读事件（如 `usage`），不阻塞业务响应。

---

## 3. 统一持久化模型

所有插件的持久化状态（远程挂载信息、启停开关、全局配置、中间件执行参数）统一存储在 SQLite `plugins` 表中：

```sql
CREATE TABLE IF NOT EXISTS plugins (
    id               VARCHAR(64)  PRIMARY KEY,
    source           VARCHAR(16)  NOT NULL DEFAULT 'ui',      -- ui | dir | config
    transport        VARCHAR(16)  NOT NULL DEFAULT 'remote',  -- remote | process | script
    enabled          BOOLEAN      NOT NULL DEFAULT TRUE,      -- 统一启停，支持停用本地 dir / config 插件
    priority         INTEGER      NOT NULL DEFAULT 100,       -- middleware 执行顺序（小优先）
    endpoint         VARCHAR(512) NOT NULL DEFAULT '',        -- 远程 URL 或本地入口
    token_ciphertext TEXT         NOT NULL DEFAULT '',        -- AES-GCM 加密的访问令牌
    timeout_ms       INTEGER      NOT NULL DEFAULT 30000,     -- 调用超时（ms）
    fail_policy      VARCHAR(16)  NOT NULL DEFAULT 'open',    -- open | closed（middleware 使用）
    options          TEXT         NOT NULL DEFAULT '{}' CHECK (json_valid(options)),
    created_at       TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at       TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);
```

- `source = 'ui'` 的远程插件：完整记录 `endpoint`、`token_ciphertext`、状态与配置，重启后自动恢复。
- `source = 'dir'` / `'config'` 的插件：默认由磁盘目录或 `gateway.yaml` 发现；当管理员在控制台修改 `enabled`、`options`、`timeout_ms`、`priority` 或 `fail_policy` 时，在 `plugins` 表持久化覆写记录，重载或重启后保持生效。

---

## 4. 请求管道扩展切点

业务请求路径开放以下 **3 个稳定切点**（无启用的 `middleware` / `hook` 插件时零分配直通）：

```text
Client Request (HTTP / WS)
  │
  ▼ 1. 鉴权 + 参数解析
  │
  ▼ [Seam A: BeforeRoute]   ── 同步 middleware（POST /middleware/before-route，按 priority 升序执行）
  │    可读写：model / voice / input(TTS文本) / input_format / speed / language / instructions / prompt / extra
  │    可动作：continue / modify / reject (4xx)
  │
  ▼ 2. ACL 校验 + 限额预留 + 账号池调度 + Driver 执行 + Go 原生媒体转码
  │    ★ 音频二进制流直通，不经过任何插件中间件
  │
  ▼ [Seam B: AfterASR]      ── 同步 middleware（POST /middleware/after-asr，仅 ASR 文本结果）
  │    可读写：text / language / segments
  │    可动作：continue / modify / reject
  │
  ▼ 3. 返回客户端响应
  │
  ▼ [Seam C: OnEvent]       ── 异步 hook（POST /hook/event，有界队列 1024，永不阻塞主链路）
       只读事件：usage
```

### 异常与超时契约

- **`fail_policy = 'open'`（默认）**：同步中间件超时、返回非预期错误或崩溃时，记录告警日志与指标，自动回退到该中间件执行前的输入并继续后续链路。
- **`fail_policy = 'closed'`**：仅适用于合规强拦截类中间件（如敏感词风控），超时或异常时直接中止请求并返回明确错误码。
- **异步队列背压**：`OnEvent` 队列满时丢弃新事件并累加丢弃计数，不阻塞 HTTP/WS 响应。

---

## 5. 协议预留字段（Voice Plugin Protocol v1）

`GET /manifest` 支持以下可选扩展字段（完全向后兼容既有驱动插件）：

- `protocol_version`: 字符串，当前为 `"1"`（缺省按 `"1"` 处理）。
- `roles`: 字符串数组，支持 `"driver"`、`"middleware"`、`"hook"`（缺省按 `["driver"]` 处理）。
- `options_schema`: `ConfigField[]`，声明插件级全局配置表单，管理台直接复用 `SchemaForm` 渲染；保存后的 `options` 随请求 `config._meta.plugin_options` 透传给插件。

完整端点规范见 [`plugins/PROTOCOL.md`](../plugins/PROTOCOL.md)。

---

## 6. 管理台信息架构

管理台将「供应商」与「插件」解耦为独立的一级入口：

- **语音服务 → 供应商（`/admin/providers`）**：专注管理已接入的供应商实例、账号池、模型与音色；添加供应商时可直接选择由外部 `driver` 插件注册的模板。
- **网关管理 → 插件（`/admin/plugins`）**：统一管理网关全部扩展插件，支持按角色（供应商驱动 / 请求中间件 / 异步钩子）筛选、在线启停（`enabled`）、配置插件级 `options` 与超时策略、重载扫描、挂载/卸载远程插件，以及从已启用的驱动插件一键跳转创建供应商实例。
