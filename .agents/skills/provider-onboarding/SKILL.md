---
name: provider-onboarding
description: >-
  Research and onboard a new TTS/ASR voice provider into Dolphin.
  Use when the user asks to integrate, survey, or add a new speech/voice supplier
  (e.g., "接入新供应商", "调研某语音厂商", "新增内置驱动", "写供应商 catalog",
  "onboard a new voice provider", "add a new TTS/ASR driver or plugin").
---

# Dolphin 新语音供应商调研与接入指南

用于将新的语音（TTS / ASR / 音色克隆与设计）供应商接入 Dolphin 时的**官方文档调研、协议映射、目录编写与契约校验**全流程。

---

## 执行流程

### 第一步：判断接入路径（动手前先确认）
1. 核查目标供应商是否完全兼容 OpenAI `/v1/audio/speech` 或 `/v1/audio/transcriptions`：
   - 若完全兼容：优先使用内置 `openai_compat` 通用驱动，无需新建驱动代码。
   - 若不兼容或有独立流式/音色能力：向用户确认是做成**内置 Go 驱动**（`internal/driver/<vendor>` + `catalog/<vendor>.yaml`）还是**外部插件**（见 `plugins/PROTOCOL.md`）。

### 第二步：按规范调研官方文档
读取并使用 [references/research-template.md](./references/research-template.md) 作为完整调研清单与输出模板，逐节采集以下 8 类信息：
1. 基础信息、地域与域名（`Manifest`）
2. 鉴权方式、多鉴权差异与凭证探活（`ConfigSchema` / `AuthChecker` / `HealthChecker`）
3. 模型清单、能力模式与生命周期（`models`）
4. 音频格式、格式特例与编解码载荷（`AudioSpec` / `format_rules`）
5. 顶层参数映射、私有参数表与保留字段（`params` / `extra_params` / `ApplyExtraBase`）
6. 音色体系、官方试听链接与克隆/设计接口（`voices` / `VoiceCapabilities`）
7. HTTP / SSE / WebSocket 完整报文与状态机
8. 错误码映射、限流重试与控制台前置开通条件（`UpstreamError`）

**调研硬性约束：**
- 严禁凭记忆编造模型 ID、音色 ID、试听 URL、参数枚举或错误码；每一节必须附实际查阅的官方文档 URL。
- 文档未写明或存在矛盾处，显式标注「文档未提及 / 待实测确认」，并汇总到报告末尾的「待实测确认清单」。

### 第三步：输出调研报告与 Catalog 草案
- 按模板输出结构化调研报告，并附 `catalog/<vendor>.yaml` 草案骨架。
- 如用户仅要求调研，在此停止并等待确认后再写代码。

### 第四步：落地实现（仅在用户确认开发时执行）
#### 路径 A：内置 Go 驱动
改动范围严格限定在以下位置：
1. `catalog/<vendor>.yaml`：严格匹配 `driver.VendorCatalog` 字段（YAML 解码启用 `KnownFields(true)`，不允许未知字段）。
2. `internal/driver/<vendor>/`：实现 `driver.Driver` 及按需实现可选接口（`HealthChecker` / `AuthChecker` / `VoiceCloner` / `VoiceDesigner` / `VoiceManager`）。
3. `internal/driver/builtin/register.go`：注册新驱动。
4. `internal/driver/builtin/register_test.go`：更新内置驱动与嵌入 catalog 数量断言，并补充该驱动的流式/保留字/参数单测。
5. `internal/driver/builtin/contract_test.go`：若属于多鉴权或多协议驱动，将其加入 `multiAuthDrivers` / `multiProtocolDrivers`。
6. `internal/arch_test.go`：将新驱动 ID 加入 `forbiddenVendors`，防止业务层硬编码。
7. 前端（可选但推荐）：
   - `web/src/features/providers/ProviderIcon.tsx`：补充供应商图标。
   - `web/src/features/providers/AddProviderDialog.tsx`：仅当属于多鉴权模式驱动时，在 `MULTI_AUTH_MODES` 补充鉴权切换项。

#### 路径 B：外部插件
按 `plugins/PROTOCOL.md` 实现 `/manifest`、`/tts`、`/asr` 及可选 `/health`、`/voices*`、`/stream` 端点，提供 `plugin.yaml` 放入 `plugins.dir`。

---

## Dolphin 架构与契约红线（编写与评审必查）

1. **依赖边界（`internal/arch_test.go`）**：`internal/driver/<vendor>` 只能导入 `internal/driver`、`internal/media`、`internal/upstream`，禁止跨包依赖 `server` / `runtime` / `store`。
2. **业务层厂商无关**：`internal/server/business_*.go` 禁止出现具体供应商 ID，差异全部通过 `Manifest`、`ModelSpec`、`VoiceCapabilities` 表达。
3. **TTS 模式单调性（`contract_test.go`）**：
   - `modes` 含 `duplex` 时必须同时包含 `stream` 与 `sync`；
   - `modes` 含 `stream` 时必须同时包含 `sync`；
   - `Manifest.Capabilities`（`StreamingTTS` / `DuplexTTS` / `RealtimeASR`）必须与模型声明的 `modes` 一致。
4. **Catalog 严格约束（`register_test.go`）**：
   - TTS 模型的 `audio.default.sample_rate` 必须非零；
   - `extra_params` 中 `type: object` 最多 1 层子属性（不可嵌套 `object`），更深结构声明为 `type: json`；
   - `voices[*].preview_url` 如填写必须是 `https://` 官方真实链接；
   - 每个模型和音色覆盖的默认参数值必须能通过 `ValidateTTSParams` / `ValidateASRParams` 自校验。
5. **保留字段保护**：构建上游请求体时，必须先通过 `driver.ApplyExtraBase(req.Extra, reserved...)` 合并用户私有参数，再由驱动写入网关托管的核心字段，防止 `extra` 篡改模型、音色、路由或格式字段。
6. **首包前置与流取消**：HTTP 流式合成优先复用 `driver.StreamChunks` / `driver.StreamFromSession`，确保鉴权/上游错误在返回 HTTP 200 前暴露，且客户端断开时立即关闭上游连接。

---

## 验证步骤

完成开发或修改后，执行以下检查确认全部通过：
```bash
go test -race ./internal/driver/... ./internal/
make check
```
确认 `TestAllBuiltinCatalogContracts`、`TestAllEmbeddedCatalogsStrictYAML`、`TestInternalDependencyBoundaries`、`TestServerBusinessLayerVendorAgnostic` 均无报错。
