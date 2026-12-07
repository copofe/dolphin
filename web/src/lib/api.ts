// Clean typed client for Voice Gateway v3 Admin API (/admin/api/*)

export interface ConfigOption {
  value: string;
  label: string;
}

export interface ConfigField {
  key: string;
  label: string;
  type: "string" | "number" | "boolean" | "select";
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

export interface AudioSpec {
  formats: string[];
  sample_rates?: number[];
  channels?: number[];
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
  audio: AudioSpec;
  languages?: string[];
  input_formats?: string[];
  max_audio_ms?: number;
  supports_voice_discovery?: boolean;
  status?: "active" | "deprecated" | "retired";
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

export interface ProviderSummary {
  provider: ProviderRecord;
  configured: boolean;
  key_count: number;
  active_keys: number;
  enabled_models: number;
  enabled_voices: number;
  warning_models?: number;
  driver_loaded: boolean;
}

export interface ProviderKey {
  id: string;
  provider_id: string;
  label: string;
  fingerprint: string;
  weight: number;
  priority: number;
  enabled: boolean;
  created_at: string;
}

export interface CustomVoice {
  id: string;
  name: string;
  languages?: string[];
  gender?: string;
  category?: string;
  tags?: string[];
}

export interface VoiceView {
  id: string;
  name: string;
  languages?: string[];
  gender?: string;
  category?: string;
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
  sunset_at?: string;
  replaced_by?: string;
  catalog_missing?: boolean;
  is_custom: boolean;
  enabled: boolean;
  modes: string[];
  audio: AudioSpec;
  languages?: string[];
  input_formats?: string[];
  max_audio_ms?: number;
  params?: Record<string, ParamSpec>;
  extra_params?: Record<string, ParamSpec>;
  voice_policy: "selected" | "all";
  default_voice?: string;
  enabled_voices?: string[];
  custom_voices?: CustomVoice[];
  default_extra?: Record<string, unknown>;
  voices?: VoiceView[];
}

export interface ProviderDetail {
  configured: boolean;
  manifest: DriverManifest;
  provider: ProviderRecord;
  keys: ProviderKey[];
  models: ModelView[];
}

export interface PlaygroundModel {
  id: string;
  provider: string;
  provider_name: string;
  driver: string;
  type: "tts" | "asr";
  display_name: string;
  description?: string;
  modes: string[];
  audio: AudioSpec;
  languages?: string[];
  params?: Record<string, ParamSpec>;
  extra_params?: Record<string, ParamSpec>;
  allow_unknown_extra?: boolean;
  default_voice?: string;
  voice_count?: number;
  is_alias?: boolean;
  strategy?: string;
}

export interface PlaygroundVoice {
  id: string;
  display_name: string;
  languages?: string[];
  gender?: string;
  category?: string;
  tags?: string[];
  is_default: boolean;
  param_overrides?: VoiceParamOverride;
}

export interface APIKeyRecord {
  id: string;
  name: string;
  owner_tag: string;
  key_prefix: string;
  allowed_models: string[];
  rpm_limit: number;
  daily_char_limit: number;
  daily_audio_ms_limit: number;
  status: "active" | "revoked";
  expires_at?: string;
  last_used_at?: string;
  created_at: string;
}

export interface FallbackTarget {
  provider_id: string;
  model_id: string;
  voice_id?: string;
}

export interface FallbackAlias {
  id: string;
  type: "asr" | "tts";
  strategy: "failover" | "round_robin" | "lowest_ttfa";
  on_unsupported_param: "ignore" | "error";
  targets: FallbackTarget[];
  enabled: boolean;
  updated_at?: string;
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

export interface PluginInfo {
  id: string;
  name: string;
  kind: "process" | "remote";
  status: string;
  endpoint?: string;
  error?: string;
}

export interface AuthState {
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

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`/admin/api${path}`, {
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
  listProviders: () =>
    req<{ snapshot_version: number; data: ProviderSummary[] }>("/providers"),
  getProvider: (id: string) =>
    req<ProviderDetail>(`/providers/${encodeURIComponent(id)}`),
  upsertProvider: (
    id: string,
    payload: {
      driver_id: string;
      name?: string;
      enabled?: boolean;
      region?: string;
      base_url?: string;
      settings?: Record<string, unknown>;
      secrets?: Record<string, unknown>;
      key_label?: string;
    },
  ) =>
    req<{ provider: ProviderRecord; snapshot_version: number }>(
      `/providers/${encodeURIComponent(id)}`,
      { method: "PUT", body: JSON.stringify(payload) },
    ),
  deleteProvider: (id: string) =>
    req<void>(`/providers/${encodeURIComponent(id)}`, { method: "DELETE" }),
  testProvider: (id: string) =>
    req<{ ok: boolean; latency_ms: number; error?: string }>(
      `/providers/${encodeURIComponent(id)}/test`,
      { method: "POST" },
    ),

  // Multi-key pool
  addProviderKey: (
    providerId: string,
    payload: { label: string; secrets: Record<string, unknown>; priority?: number; weight?: number },
  ) =>
    req<ProviderKey>(`/providers/${encodeURIComponent(providerId)}/keys`, {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updateProviderKey: (
    providerId: string,
    keyId: string,
    payload: { label?: string; enabled?: boolean; priority?: number; secrets?: Record<string, unknown> },
  ) =>
    req<ProviderKey>(
      `/providers/${encodeURIComponent(providerId)}/keys/${encodeURIComponent(keyId)}`,
      { method: "PATCH", body: JSON.stringify(payload) },
    ),
  deleteProviderKey: (providerId: string, keyId: string) =>
    req<void>(
      `/providers/${encodeURIComponent(providerId)}/keys/${encodeURIComponent(keyId)}`,
      { method: "DELETE" },
    ),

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
      default_extra?: Record<string, unknown>;
    },
  ) =>
    req<{ model: unknown; snapshot_version: number }>(
      `/providers/${encodeURIComponent(providerId)}/models`,
      { method: "PUT", body: JSON.stringify(payload) },
    ),
  deleteModel: (providerId: string, modelId: string) =>
    req<void>(
      `/providers/${encodeURIComponent(providerId)}/models?model_id=${encodeURIComponent(modelId)}`,
      { method: "DELETE" },
    ),
  syncModels: (providerId: string) =>
    req<{ discovered: number; models: ModelSpec[] }>(
      `/providers/${encodeURIComponent(providerId)}/models/sync`,
      { method: "POST" },
    ),
  syncVoices: (providerId: string, modelId: string) =>
    req<{ discovered: number; voices: VoiceView[] }>(
      `/providers/${encodeURIComponent(providerId)}/voices/sync`,
      { method: "POST", body: JSON.stringify({ model_id: modelId }) },
    ),
  previewVoice: async (
    providerId: string,
    modelId: string,
    voiceId: string,
    text?: string,
  ): Promise<Blob> => {
    const res = await fetch(
      `/admin/api/providers/${encodeURIComponent(providerId)}/voices/preview`,
      {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ model_id: modelId, voice_id: voiceId, text }),
      },
    );
    if (!res.ok) {
      let msg = `试听失败 (${res.status})`;
      try {
        const j = await res.json();
        msg = j?.error?.message || msg;
      } catch {}
      throw new ApiError(res.status, "PREVIEW_FAILED", msg);
    }
    return res.blob();
  },

  // Zero-prerequisite Admin Playground
  playgroundModels: (type?: "tts" | "asr") =>
    req<{ snapshot_version: number; data: PlaygroundModel[] }>(
      `/playground/models${type ? `?type=${type}` : ""}`,
    ),
  playgroundVoices: (modelId: string) =>
    req<{ model: string; default_voice: string; data: PlaygroundVoice[] }>(
      `/playground/voices?model=${encodeURIComponent(modelId)}`,
    ),
  playgroundSpeech: async (payload: Record<string, unknown>) => {
    const res = await fetch("/admin/api/playground/speech", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      let msg = `合成失败 (${res.status})`;
      try {
        const j = await res.json();
        msg = j?.error?.message || msg;
      } catch {}
      throw new ApiError(res.status, "SPEECH_FAILED", msg);
    }
    return {
      blob: await res.blob(),
      contentType: res.headers.get("Content-Type") || "audio/mpeg",
      ttfaMs: Number(res.headers.get("X-Voice-TTFA-MS") || "0"),
      provider: res.headers.get("X-Voice-Provider") || "",
      model: res.headers.get("X-Voice-Model") || "",
      ignoredParams: res.headers.get("X-Voice-Ignored-Params") || "",
    };
  },
  playgroundTranscribe: async (form: FormData) => {
    const res = await fetch("/admin/api/playground/transcriptions", {
      method: "POST",
      credentials: "same-origin",
      body: form,
    });
    const text = await res.text();
    if (!res.ok) {
      let msg = `转写失败 (${res.status})`;
      try {
        const j = JSON.parse(text);
        msg = j?.error?.message || msg;
      } catch {}
      throw new ApiError(res.status, "ASR_FAILED", msg);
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
    owner_tag?: string;
    allowed_models?: string[];
    rpm_limit?: number;
    daily_char_limit?: number;
    daily_audio_ms_limit?: number;
  }) =>
    req<{ key: APIKeyRecord; api_key: string }>("/api-keys", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updateAPIKey: (
    id: string,
    payload: {
      name?: string;
      owner_tag?: string;
      allowed_models?: string[];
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

  // Fallback Aliases
  listAliases: () => req<{ data: FallbackAlias[] }>("/aliases"),
  upsertAlias: (payload: Partial<FallbackAlias>) =>
    req<FallbackAlias>("/aliases", { method: "PUT", body: JSON.stringify(payload) }),
  deleteAlias: (id: string) =>
    req<void>(`/aliases/${id}`, { method: "DELETE" }),

  // Usage, Audit, Catalog & Plugins
  usageOverview: (hours = 24) => req<UsageOverview>(`/usage?hours=${hours}`),
  auditLogs: (limit = 50) => req<{ data: AuditEntry[] }>(`/audit?limit=${limit}`),
  reloadCatalog: () =>
    req<{ status: string; snapshot_version: number }>("/catalog/reload", { method: "POST" }),
  listPlugins: () => req<{ data: PluginInfo[] }>("/plugins"),
  reloadPlugins: () =>
    req<{ data: PluginInfo[]; snapshot_version: number }>("/plugins/reload", { method: "POST" }),
  addRemotePlugin: (payload: { id?: string; url: string; token?: string; timeout_sec?: number }) =>
    req<{ data: PluginInfo[] }>("/plugins/remote", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  removeRemotePlugin: (id: string) =>
    req<void>(`/plugins/remote/${encodeURIComponent(id)}`, { method: "DELETE" }),
};

export function playgroundWSUrl(path: "/speech/stream" | "/transcriptions/stream"): string {
  const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${window.location.host}/admin/api/playground${path}`;
}
