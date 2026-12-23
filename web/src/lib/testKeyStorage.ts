export const TEST_KEY_STORAGE_KEY = "dolphin-studio-test-key";
export const TEST_KEY_PLACEHOLDER = "sk-dolphin-YOUR_API_KEY";
export const ENV_KEY_SENTINEL = "__ENV__";

export interface CachedTestKey {
  id: string;
  name: string;
  key: string;
}

export function loadCachedTestKey(): CachedTestKey | null {
  if (typeof window === "undefined") return null;
  try {
    const raw = window.localStorage.getItem(TEST_KEY_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<CachedTestKey>;
    if (typeof parsed.key === "string" && parsed.key.trim()) {
      return {
        id: typeof parsed.id === "string" ? parsed.id : "",
        name: typeof parsed.name === "string" ? parsed.name : "测试台本地密钥",
        key: parsed.key.trim(),
      };
    }
  } catch {
    // ignore corrupted localStorage value
  }
  return null;
}

export function saveCachedTestKey(entry: CachedTestKey): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(TEST_KEY_STORAGE_KEY, JSON.stringify(entry));
  } catch {
    // ignore storage quota errors
  }
}

export function clearCachedTestKey(): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.removeItem(TEST_KEY_STORAGE_KEY);
  } catch {
    // ignore
  }
}

export function maskApiKey(secret: string): string {
  const s = secret.trim();
  if (!s) return TEST_KEY_PLACEHOLDER;
  if (s.length <= 16) return `${s.slice(0, 6)}••••${s.slice(-2)}`;
  return `${s.slice(0, 14)}••••${s.slice(-4)}`;
}
