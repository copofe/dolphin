// Clean typed client for Dolphin Admin API (/admin/api/*)

export interface ConfigOption {
  value: string;
  label: string;
}

export interface ConfigField {
  scope: "provider" | "account";
  key: string;
  label: string;
  type: "string" | "number" | "boolean" | "select" | "textarea";
  secret?: boolean;
  required?: boolean;
  placeholder?: string;
  default?: unknown;
  options?: ConfigOption[];
  hint?: string;
  advanced?: boolean;
}

export interface RegionOption {
  id: string;
  label: string;
  endpoint?: string;
}

export interface DriverCapabilities {
  dynamic_models?: boolean;
  dynamic_voices?: boolean;
  streaming_tts?: boolean;
  duplex_tts?: boolean;
  realtime_asr?: boolean;
  voice_clone?: boolean;
  voice_design?: boolean;
}

export interface VoiceCapabilities {
  preset?: boolean;
  clone?: "" | "asset" | "inline";
  design?: "" | "asset" | "inline";
  voice_id_mode?: "auto" | "optional" | "required";
  clone_formats?: string[];
  max_clone_bytes?: number;
}

export interface ParamSpec {
  type: "string" | "number" | "integer" | "boolean" | "array" | "object" | "json";
  label?: string;
  description?: string;
  placeholder?: string;
  min?: number;
  max?: number;
  enum?: Array<string | number | boolean>;
  default?: unknown;
  items?: ParamSpec;
  properties?: Record<string, ParamSpec>;
}

export interface AudioFormat {
  format: string;
  sample_rate: number;
  channels: number;
}

export interface AudioFormatRule {
  sample_rates?: number[];
  channels?: number[];
  modes?: string[];
  default_sample_rate?: number;
}

export interface AudioSpec {
  formats: string[];
  sample_rates?: number[];
  channels?: number[];
  format_rules?: Record<string, AudioFormatRule>;
  default: AudioFormat;
}

export interface VoiceParamOverride {
  params?: Record<string, ParamSpec>;
  extra_params?: Record<string, ParamSpec>;
}

export interface ModelSpec {
  id: string;
  display_name: string;
  operation: "tts" | "asr";
  description?: string;
  modes: string[];
  regions?: string[];
  auth_modes?: string[];
  audio: AudioSpec;
  languages?: string[];
  input_formats?: string[];
  max_audio_ms?: number;
  max_realtime_audio_ms?: number;
  supports_voice_discovery?: boolean;
  voice_capabilities?: VoiceCapabilities;
  status?: "active" | "deprecated" | "retired";
  recommended?: boolean;
  sunset_at?: string;
  replaced_by?: string;
  params?: Record<string, ParamSpec>;
  extra_params?: Record<string, ParamSpec>;
  allow_unknown_extra?: boolean;
}

export interface DriverManifest {
  id: string;
  name: string;
  description: string;
  category: "builtin" | "compat" | "plugin";
  endpoint_mode?: "fixed" | "optional" | "required";
  homepage?: string;
  default_endpoint?: string;
  regions?: RegionOption[];
  optional_auth?: boolean;
  config_schema: ConfigField[];
  capabilities: DriverCapabilities;
  static_models?: ModelSpec[];
}

export interface ProviderRecord {
  id: string;
  driver_id: string;
  name: string;
  enabled: boolean;
  region: string;
  base_url: string;
  settings: Record<string, unknown>;
}

export interface AudioSpecOverride {
  formats: string[];
  sample_rates: number[];
  channels?: number[];
  default?: Partial<AudioFormat>;
}

export interface ModelSpecOverride {
  description?: string;
  modes?: string[];
  input_formats?: string[];
  audio?: AudioSpecOverride;
  languages?: string[];
  voice_capabilities?: VoiceCapabilities;
  params: Record<string, ParamSpec>;
  extra_params: Record<string, ParamSpec>;
  allow_unknown_extra?: boolean;
}

export interface DiscoveredModel {
  id: string;
  suggested_operation?: "tts" | "asr" | "";
  owned_by?: string;
  already_added?: boolean;
}

export interface ProviderSummary {
  provider: ProviderRecord;
  configured: boolean;
  account_count: number;
  active_accounts: number;
  cooling_accounts?: number;
  total_models?: number;
  enabled_models: number;
  enabled_tts_models?: number;
  enabled_asr_models?: number;
  enabled_voices: number;
  warning_models?: number;
  driver_loaded: boolean;
}

export interface Limits {
  max_concurrent: number;
  rpm_limit: number;
}

export interface AccountInput extends Limits {
  name: string;
  config: Record<string, unknown>;
  priority: number;
  enabled: boolean;
}

export interface AccountRuntimeStatus {
  active: number;
  cooling: boolean;
  cooldown_until_ms?: number;
  cooldown_remaining_ms?: number;
  breaker_state: "closed" | "open" | "half_open";
  breaker_failures?: number;
  ewma_ttfa_ms?: number;
}

export interface Account extends AccountInput {
  id: string;
  provider_id: string;
  fingerprint: string;
  configured_secrets: string[];
  runtime?: AccountRuntimeStatus;
}

export interface CustomVoice {
  id: string;
  name: string;
  account_id?: string;
  languages?: string[];
  gender?: string;
  category?: string;
  tags?: string[];
  preview_url?: string;
}

export interface VoiceView {
  id: string;
  name: string;
  account_id?: string;
  languages?: string[];
  gender?: string;
  category?: string;
  status?: "ready" | "training" | "failed";
  prompt?: string;
  managed?: boolean;
  tags?: string[];
  preview_url?: string;
  param_overrides?: VoiceParamOverride;
  enabled: boolean;
  is_default: boolean;
}

export interface ModelView {
  model_id: string;
  public_id: string;
  display_name: string;
  description?: string;
  operation: "tts" | "asr";
  status?: "active" | "deprecated" | "retired";
  recommended?: boolean;
  sunset_at?: string;
  replaced_by?: string;
  catalog_missing?: boolean;
  is_custom: boolean;
  enabled: boolean;
  modes: string[];
  regions?: string[];
  region_supported?: boolean;
  auth_modes?: string[];
  auth_ready?: boolean;
  auth_message?: string;
  audio: AudioSpec;
  languages?: string[];
  input_formats?: string[];
  max_audio_ms?: number;
  max_realtime_audio_ms?: number;
  supports_voice_discovery?: boolean;
  voice_capabilities?: VoiceCapabilities;
  allow_unknown_extra?: boolean;
  params?: Record<string, ParamSpec>;
  extra_params?: Record<string, ParamSpec>;
  voice_policy: "selected" | "all";
  default_voice?: string;
  enabled_voices?: string[];
  custom_voices?: CustomVoice[];
  spec?: ModelSpecOverride;
  has_custom_spec?: boolean;
  voices?: VoiceView[];
}

export interface ProviderDetail {
  configured: boolean;
  manifest: DriverManifest;
  provider: ProviderRecord;
  saved: boolean;
  accounts: Account[];
  models: ModelView[];
}

export interface PlaygroundModel {
  id: string;
  model_id?: string;
  provider: string;
  provider_name: string;
  driver: string;
  extra_driver?: string;
  type: "tts" | "asr";
  display_name: string;
  description?: string;
  status?: "active" | "deprecated" | "retired";
  recommended?: boolean;
  sunset_at?: string;
  replaced_by?: string;
  modes: string[];
  auth_modes?: string[];
  audio: AudioSpec;
  languages?: string[];
  input_formats?: string[];
  max_audio_ms?: number;
  max_realtime_audio_ms?: number;
  voice_capabilities?: VoiceCapabilities;
  params?: Record<string, ParamSpec>;
  extra_params?: Record<string, ParamSpec>;
  allow_unknown_extra?: boolean;
  default_voice?: string;
  voice_count?: number;
  is_route?: boolean;
  strategy?: string;
  pinned_target?: string;
  rules_count?: number;
  on_unsupported_param?: "ignore" | "error";
  targets?: Array<{
    model: string;
    provider: string;
    driver?: string;
    model_id: string;
    modes?: string[];
    account_id?: string;
    voice_id?: string;
    weight?: number;
  }>;
}

export interface PlaygroundVoice {
  id: string;
  display_name: string;
  languages?: string[];
  gender?: string;
  category?: string;
  status?: "ready" | "training" | "failed";
  prompt?: string;
  managed?: boolean;
  created_by_me?: boolean;
  account_id?: string;
  tags?: string[];
  preview_url?: string;
  is_default: boolean;
  param_overrides?: VoiceParamOverride;
}

export interface PlaygroundVoiceCatalogItem {
  id: string;
  display_name: string;
  model: string;
  model_id: string;
  model_display_name: string;
  provider: string;
  provider_name: string;
  driver: string;
  modes: string[];
  voice_policy: "selected" | "all";
  supports_duplex?: boolean;
  supports_stream?: boolean;
  supports_ssml?: boolean;
  supports_emotion?: boolean;
  languages?: string[];
  gender?: string;
  category?: string;
  status?: "ready" | "training" | "failed";
  managed?: boolean;
  prompt?: string;
  tags?: string[];
  preview_url?: string;
  is_default: boolean;
}

export interface PlaygroundVoiceCatalogQuery {
  provider?: string;
  model?: string;
  lang?: string;
  gender?: string;
  capability?: "" | "duplex" | "emotion" | "custom" | "preset";
  q?: string;
  offset?: number;
  limit?: number;
}

export interface PlaygroundVoiceCatalogResponse {
  snapshot_version: number;
  total: number;
  offset: number;
  limit: number;
  has_more: boolean;
  next_offset: number;
  facets?: {
    providers: Array<{ id: string; name: string }>;
    models: Array<{ id: string; display_name: string; provider: string; provider_name: string }>;
  };
  data: PlaygroundVoiceCatalogItem[];
}

export interface VoiceCapabilityTarget {
  id: string;
  model_id: string;
  display_name: string;
  provider: string;
  provider_name: string;
  driver: string;
  enabled: boolean;
  recommended?: boolean;
  voice_capabilities: VoiceCapabilities;
}

export interface ProviderVerifyResult {
  ok: boolean;
  probed: boolean;
  latency_ms: number;
  message: string;
  discovered_models: DiscoveredModel[];
}

export interface ProviderSetupResult {
  provider: ProviderRecord;
  verified: boolean;
  probed: boolean;
  latency_ms: number;
  verify_message: string;
  account_added: boolean;
  enabled_models: Array<{
    model_id: string;
    public_id: string;
    display_name: string;
    operation: "tts" | "asr";
    default_voice?: string;
  }>;
}

export interface VoiceOperationResult {
  id: string;
  voice_id: string;
  name: string;
  model: string;
  provider: string;
  account_id?: string;
  source: "clone" | "design";
  status: "ready" | "training" | "failed";
  status_message?: string;
  model_scoped?: boolean;
  prompt?: string;
  preview_text?: string;
  preview_audio?: string;
  preview_format?: string;
  preview_url?: string;
  languages?: string[];
  created_at?: string;
}

export type APIKeyScope = "tts" | "asr" | "voice:clone" | "voice:design";

export interface APIKeyRecord extends Limits {
  id: string;
  name: string;
  key_prefix: string;
  has_secret: boolean;
  scopes: APIKeyScope[];
  allowed_models: string[];
  max_voices: number;

  daily_char_limit: number;
  daily_audio_ms_limit: number;
  status: "active" | "revoked";
  expires_at?: string;
  last_used_at?: string;
  created_at: string;
}

export interface RouteTarget {
  provider_id: string;
  model_id: string;
  account_id?: string;
  voice_id?: string;
  weight?: number;
}

export interface RouteRecord {
  id: string;
  type: "asr" | "tts";
  description?: string;
  strategy: "failover" | "weight" | "lowest_ttfa";
  pinned_target?: string;
  on_unsupported_param: "ignore" | "error";
  targets: RouteTarget[];
  enabled: boolean;
  updated_at?: string;
}

export interface UsageEventRecord {
  id: number;
  request_id: string;
  api_key_id: string;
  provider_id: string;
  model_public_id: string;
  route_id?: string;
  route_attempts?: number;
  operation: string;
  mode: string;
  status_code: number;
  ttfa_ms: number;
  duration_ms: number;
  chars: number;
  audio_ms: number;
  created_at: string;
}

export interface UsageOverview {
  window_hours: number;
  requests: number;
  errors: number;
  avg_ttfa_ms: number;
  total_chars: number;
  total_audio_ms: number;
  by_model: Array<{
    model_public_id: string;
    provider_id: string;
    operation: string;
    requests: number;
    errors: number;
    avg_ttfa_ms: number;
    total_chars: number;
    total_audio_ms: number;
  }>;
  recent?: UsageEventRecord[];
}

export interface AuditEntry {
  id: number;
  actor: string;
  action: string;
  resource_type: string;
  resource_id: string;
  detail: Record<string, unknown>;
  created_at: string;
}

export type PluginRole = "driver" | "middleware" | "hook";

export interface PluginInfo {
  id: string;
  name: string;
  description?: string;
  protocol_version?: string;
  roles: PluginRole[];
  transport: "process" | "remote" | "script";
  source: "dir" | "config" | "ui";
  enabled: boolean;
  status: string;
  endpoint?: string;
  priority: number;
  timeout_ms: number;
  fail_policy: "open" | "closed";
  options: Record<string, unknown>;
  options_schema?: ConfigField[];
  error?: string;
}

export interface AuthState {
  initialized?: boolean;
  authenticated: boolean;
  needs_setup: boolean;
  username?: string;
}

export class ApiError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export function errorMessage(err: unknown, fallback = "操作失败"): string {
  if (err instanceof Error && err.message) return err.message;
  if (typeof err === "string" && err.trim()) return err;
  return fallback;
}

async function adminFetch(path: string, init?: RequestInit) {
  const response = await fetch(`/admin/api${path}`, init);
  if (response.status === 401 && !path.startsWith("/auth/")) {
    window.dispatchEvent(new Event("vg-session-expired"));
  }
  return response;
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await adminFetch(path, {
    credentials: "same-origin",
    ...init,
    headers: {
      ...(init?.body && !(init.body instanceof FormData)
        ? { "Content-Type": "application/json" }
        : {}),
      ...(init?.headers || {}),
    },
  });
  if (res.status === 204) {
    return undefined as T;
  }
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) {
    const errObj = (data as { error?: { code?: string; message?: string } })?.error;
    throw new ApiError(
      res.status,
      errObj?.code || "HTTP_ERROR",
      errObj?.message || (typeof data === "string" && data) || `请求失败 (${res.status})`,
    );
  }
  return data as T;
}

function accountPath(id: string, accountId?: string) {
  return (
    `/providers/${encodeURIComponent(id)}/accounts` +
    (accountId ? `/${encodeURIComponent(accountId)}` : "")
  );
}

export const api = {
  // Auth
  authMe: () => req<AuthState>("/auth/me"),
  authSetup: (username: string, password: string) =>
    req<{ username: string }>("/auth/setup", {
      method: "POST",
      body: JSON.stringify({ username, password }),
    }),
  authLogin: (username: string, password: string) =>
    req<{ username: string }>("/auth/login", {
      method: "POST",
      body: JSON.stringify({ username, password }),
    }),
  authLogout: () => req<void>("/auth/logout", { method: "POST" }),

  // Drivers & Providers
  listDrivers: () => req<{ data: DriverManifest[] }>("/drivers"),
  listProviders: () => req<{ snapshot_version: number; data: ProviderSummary[] }>("/providers"),
  verifyProvider: (payload: {
    driver_id: string;
    region?: string;
    base_url?: string;
    settings?: Record<string, unknown>;
    account_config?: Record<string, unknown>;
    probe_models?: boolean;
  }) =>
    req<ProviderVerifyResult>("/providers/verify", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  setupProvider: (payload: {
    id: string;
    driver_id: string;
    name?: string;
    region?: string;
    base_url?: string;
    settings?: Record<string, unknown>;
    account_name?: string;
    account_config?: Record<string, unknown>;
    skip_verify?: boolean;
    auto_enable_recommended?: boolean;
    selected_models?: Array<{ model_id: string; operation: "tts" | "asr"; display_name?: string }>;
  }) =>
    req<ProviderSetupResult>("/providers/setup", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  getProvider: (id: string) => req<ProviderDetail>(`/providers/${encodeURIComponent(id)}`),
  upsertProvider: (
    id: string,
    payload: {
      driver_id: string;
      name?: string;
      enabled?: boolean;
      region?: string;
      base_url?: string;
      settings?: Record<string, unknown>;
    },
  ) =>
    req<ProviderDetail>(`/providers/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  deleteProvider: (id: string) =>
    req<void>(`/providers/${encodeURIComponent(id)}`, { method: "DELETE" }),
  testAccount: (id: string, accountId: string) =>
    req<{ ok?: boolean; probed: boolean; latency_ms: number; message: string }>(
      accountPath(id, accountId) + "/test",
      { method: "POST" },
    ),
  saveAccount: (id: string, payload: Partial<AccountInput>, accountId?: string) =>
    req<Account>(accountPath(id, accountId), {
      method: accountId ? "PATCH" : "POST",
      body: JSON.stringify(payload),
    }),
  deleteAccount: (id: string, accountId: string) =>
    req<void>(accountPath(id, accountId), { method: "DELETE" }),

  // Models & Voices
  upsertModel: (
    providerId: string,
    payload: {
      model_id: string;
      is_custom?: boolean;
      operation?: "tts" | "asr";
      display_name?: string;
      public_id?: string;
      enabled?: boolean;
      default_voice?: string;
      voice_policy?: "selected" | "all";
      enabled_voices?: string[];
      custom_voices?: CustomVoice[];
      spec?: ModelSpecOverride;
      clear_spec?: boolean;
    },
  ) =>
    req<{ model: unknown; snapshot_version: number; sync_warning?: string }>(
      `/providers/${encodeURIComponent(providerId)}/models`,
      { method: "PUT", body: JSON.stringify(payload) },
    ),
  deleteModel: (providerId: string, modelId: string) =>
    req<void>(
      `/providers/${encodeURIComponent(providerId)}/models?model_id=${encodeURIComponent(modelId)}`,
      { method: "DELETE" },
    ),
  probeModels: (providerId: string) =>
    req<{ supported: boolean; message?: string; models: DiscoveredModel[] }>(
      `/providers/${encodeURIComponent(providerId)}/models/probe`,
      { method: "POST" },
    ),
  syncVoices: (providerId: string, modelId: string) =>
    req<{ supported?: boolean; message?: string; discovered: number; voices: VoiceView[] }>(
      `/providers/${encodeURIComponent(providerId)}/voices/sync`,
      { method: "POST", body: JSON.stringify({ model_id: modelId }) },
    ),

  // Zero-prerequisite Admin Playground
  playgroundModels: (type?: "tts" | "asr") =>
    req<{ snapshot_version: number; data: PlaygroundModel[] }>(
      `/playground/models${type ? `?type=${type}` : ""}`,
    ),
  playgroundVoices: (modelId: string, source?: string) =>
    req<{
      model: string;
      default_voice: string;
      voice_policy?: "selected" | "all";
      voice_capabilities?: VoiceCapabilities;
      modes?: string[];
      input_formats?: string[];
      audio: AudioSpec;
      params?: Record<string, ParamSpec>;
      extra_params?: Record<string, ParamSpec>;
      allow_unknown_extra?: boolean;
      snapshot_version?: number;
      data: PlaygroundVoice[];
    }>(
      `/playground/voices?model=${encodeURIComponent(modelId)}${
        source ? `&source=${encodeURIComponent(source)}` : ""
      }`,
    ),
  playgroundVoicesCatalog: (query?: PlaygroundVoiceCatalogQuery) => {
    const sp = new URLSearchParams();
    if (query?.provider) sp.set("provider", query.provider);
    if (query?.model) sp.set("model", query.model);
    if (query?.lang) sp.set("lang", query.lang);
    if (query?.gender) sp.set("gender", query.gender);
    if (query?.capability) sp.set("capability", query.capability);
    if (query?.q?.trim()) sp.set("q", query.q.trim());
    if (query?.offset !== undefined && query.offset > 0) sp.set("offset", String(query.offset));
    if (query?.limit !== undefined && query.limit > 0) sp.set("limit", String(query.limit));
    const qs = sp.toString();
    return req<PlaygroundVoiceCatalogResponse>(`/playground/voices/catalog${qs ? `?${qs}` : ""}`);
  },
  playgroundVoiceCapabilities: () =>
    req<{ clone: VoiceCapabilityTarget[]; design: VoiceCapabilityTarget[] }>(
      "/playground/voice-capabilities",
    ),
  playgroundCloneVoice: (body: FormData | Record<string, unknown>) =>
    req<VoiceOperationResult>("/playground/voices/clone", {
      method: "POST",
      body: body instanceof FormData ? body : JSON.stringify(body),
    }),
  playgroundDesignVoice: (payload: {
    model: string;
    prompt: string;
    preview_text: string;
    voice_id?: string;
    name?: string;
    language?: string;
    account_id?: string;
    extra?: Record<string, unknown>;
  }) =>
    req<VoiceOperationResult>("/playground/voices/design", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  playgroundVoiceStatus: (modelId: string, voiceId: string, refresh = false) =>
    req<VoiceOperationResult>(
      `/playground/voices/${encodeURIComponent(voiceId)}?model=${encodeURIComponent(modelId)}${
        refresh ? "&refresh=true" : ""
      }`,
    ),
  playgroundDeleteVoice: (modelId: string, voiceId: string) =>
    req<{ deleted: boolean; id: string; voice_id: string; model: string }>(
      `/playground/voices/${encodeURIComponent(voiceId)}?model=${encodeURIComponent(modelId)}`,
      { method: "DELETE" },
    ),
  playgroundSpeech: async (payload: Record<string, unknown>) => {
    const res = await adminFetch("/playground/speech", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      let code = "SPEECH_FAILED";
      let msg = `合成失败 (${res.status})`;
      try {
        const j = await res.json();
        code = j?.error?.code || code;
        msg = j?.error?.message || msg;
      } catch {}
      throw new ApiError(res.status, code, msg);
    }
    const contentType = res.headers.get("Content-Type") || "audio/mpeg";
    return {
      blob: await res.blob(),
      contentType,
      ttfaMs: Number(res.headers.get("X-Voice-TTFA-MS") || "0"),
      provider: res.headers.get("X-Voice-Provider") || "",
      model: res.headers.get("X-Voice-Model") || "",
      mode: res.headers.get("X-Voice-Mode") || "",
      ignoredParams: res.headers.get("X-Voice-Ignored-Params") || "",
    };
  },
  playgroundSpeechStream: async (
    payload: Record<string, unknown>,
    opts: {
      signal?: AbortSignal;
      onHeaders?: (meta: {
        contentType: string;
        ttfaMs: number;
        provider: string;
        model: string;
        mode: string;
        ignoredParams: string;
      }) => void;
      onChunk: (chunk: ArrayBuffer) => void;
    },
  ) => {
    const res = await adminFetch("/playground/speech", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
      signal: opts.signal,
    });
    if (!res.ok) {
      let code = "SPEECH_FAILED";
      let msg = `合成失败 (${res.status})`;
      try {
        const j = await res.json();
        code = j?.error?.code || code;
        msg = j?.error?.message || msg;
      } catch {}
      throw new ApiError(res.status, code, msg);
    }
    const meta = {
      contentType: res.headers.get("Content-Type") || "audio/mpeg",
      ttfaMs: Number(res.headers.get("X-Voice-TTFA-MS") || "0"),
      provider: res.headers.get("X-Voice-Provider") || "",
      model: res.headers.get("X-Voice-Model") || "",
      mode: res.headers.get("X-Voice-Mode") || "stream",
      ignoredParams: res.headers.get("X-Voice-Ignored-Params") || "",
    };
    opts.onHeaders?.(meta);

    let totalBytes = 0;
    const reader = res.body?.getReader();
    if (reader) {
      try {
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          if (value && value.byteLength > 0) {
            const copy = value.buffer.slice(value.byteOffset, value.byteOffset + value.byteLength);
            totalBytes += copy.byteLength;
            opts.onChunk(copy);
          }
        }
      } finally {
        reader.releaseLock();
      }
    } else {
      const buf = await res.arrayBuffer();
      if (buf.byteLength > 0) {
        totalBytes = buf.byteLength;
        opts.onChunk(buf);
      }
    }
    return { ...meta, totalBytes };
  },
  playgroundTranscribe: async (form: FormData) => {
    const res = await adminFetch("/playground/transcriptions", {
      method: "POST",
      credentials: "same-origin",
      body: form,
    });
    const text = await res.text();
    if (!res.ok) {
      let code = "ASR_FAILED";
      let msg = `转写失败 (${res.status})`;
      try {
        const j = JSON.parse(text);
        code = j?.error?.code || code;
        msg = j?.error?.message || msg;
      } catch {}
      throw new ApiError(res.status, code, msg);
    }
    return {
      raw: text,
      ttfaMs: Number(res.headers.get("X-Voice-TTFA-MS") || "0"),
      provider: res.headers.get("X-Voice-Provider") || "",
    };
  },

  // API Keys
  listAPIKeys: () => req<{ data: APIKeyRecord[] }>("/api-keys"),
  createAPIKey: (payload: {
    name: string;
    scopes?: APIKeyScope[];
    allowed_models?: string[];
    max_voices?: number;
    max_concurrent?: number;
    rpm_limit?: number;
    daily_char_limit?: number;
    daily_audio_ms_limit?: number;
    expires_at?: string;
  }) =>
    req<{ key: APIKeyRecord; api_key: string }>("/api-keys", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  revealAPIKey: (id: string) =>
    req<{ api_key: string }>(`/api-keys/${encodeURIComponent(id)}/secret`),
  updateAPIKey: (
    id: string,
    payload: {
      name?: string;
      scopes?: APIKeyScope[];
      allowed_models?: string[];
      max_voices?: number;
      max_concurrent?: number;
      rpm_limit?: number;
      daily_char_limit?: number;
      daily_audio_ms_limit?: number;
      status?: "active" | "revoked";
    },
  ) =>
    req<APIKeyRecord>(`/api-keys/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(payload),
    }),
  deleteAPIKey: (id: string) =>
    req<void>(`/api-keys/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Model Routes
  listRoutes: () => req<{ data: RouteRecord[] }>("/routes"),
  upsertRoute: (payload: Partial<RouteRecord>) =>
    req<RouteRecord>("/routes", { method: "PUT", body: JSON.stringify(payload) }),
  pinRoute: (id: string, pinnedTarget: string) =>
    req<RouteRecord>("/routes/pin", {
      method: "PATCH",
      body: JSON.stringify({ id, pinned_target: pinnedTarget }),
    }),
  deleteRoute: (id: string) =>
    req<void>(`/routes/${id.split("/").map(encodeURIComponent).join("/")}`, { method: "DELETE" }),

  // Usage, Audit, Catalog & Plugins
  concurrency: () =>
    req<{
      active: Record<string, number>;
      accounts: Pick<Account, "id" | "provider_id" | "name" | "enabled" | "max_concurrent">[];
      status?: Record<string, AccountRuntimeStatus>;
      current: number;
      peak: number;
      rejected: number;
    }>("/concurrency"),
  usageOverview: (hours = 24) => req<UsageOverview>(`/usage?hours=${hours}`),
  auditLogs: (limit = 50) => req<{ data: AuditEntry[] }>(`/audit?limit=${limit}`),
  reloadCatalog: () =>
    req<{ ok: boolean; snapshot_version: number }>("/catalog/reload", { method: "POST" }),
  listPlugins: () => req<{ data: PluginInfo[] }>("/plugins"),
  reloadPlugins: () =>
    req<{ ok: boolean; data: PluginInfo[] }>("/plugins/reload", { method: "POST" }),
  addRemotePlugin: (payload: { id?: string; url: string; token?: string; timeout_sec?: number }) =>
    req<{ ok: boolean; id?: string; data: PluginInfo[] }>("/plugins/remote", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updatePlugin: (
    id: string,
    payload: {
      enabled?: boolean;
      priority?: number;
      timeout_ms?: number;
      fail_policy?: "open" | "closed";
      options?: Record<string, unknown>;
    },
  ) =>
    req<{ ok: boolean; plugin: PluginInfo; data: PluginInfo[] }>(
      `/plugins/${encodeURIComponent(id)}`,
      {
        method: "PATCH",
        body: JSON.stringify(payload),
      },
    ),
  removeRemotePlugin: (id: string) =>
    req<void>(`/plugins/remote/${encodeURIComponent(id)}`, { method: "DELETE" }),
};

export function playgroundWSUrl(path: "/speech/stream" | "/transcriptions/stream"): string {
  const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${window.location.host}/admin/api/playground${path}`;
}
