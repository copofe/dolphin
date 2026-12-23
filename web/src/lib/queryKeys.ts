import { queryClient } from "./query";

/**
 * Single Source of Truth for all client-side cache keys and cross-page invalidations.
 * Never hand-write raw string query keys in feature pages.
 */
export const queryKeys = {
  session: () => ["session"] as const,
  providers: () => ["providers"] as const,
  providersWorkspace: () => ["providers", "workspace"] as const,
  models: () => ["models"] as const,
  modelVoices: (modelId: string) => ["models", "voices", modelId] as const,
  voicesCatalog: () => ["models", "voices-catalog"] as const,
  voiceCapabilities: () => ["models", "voice-capabilities"] as const,
  routes: () => ["routes"] as const,
  plugins: () => ["plugins"] as const,
  access: () => ["access"] as const,
  apiKeys: () => ["access", "keys"] as const,
  audit: () => ["access", "audit"] as const,
  usage: (hours: number) => ["usage", hours] as const,
  concurrency: () => ["concurrency"] as const,
} as const;

export function invalidateProvidersAndModels() {
  queryClient.invalidateQueries({ queryKey: queryKeys.providers() });
  queryClient.invalidateQueries({ queryKey: queryKeys.models() });
  queryClient.invalidateQueries({ queryKey: queryKeys.concurrency() });
}

export function invalidateRoutesAndModels() {
  queryClient.invalidateQueries({ queryKey: queryKeys.routes() });
  queryClient.invalidateQueries({ queryKey: queryKeys.models() });
}

export function invalidateAccess() {
  queryClient.invalidateQueries({ queryKey: queryKeys.access() });
}
