import { describe, expect, it } from "vitest";
import {
  addRule,
  normalizeStoredAllowedModels,
  removeRule,
  toggleAllModels,
  toggleProviderWildcard,
  toggleSingleModel,
  validateModelRule,
} from "./AllowedModelsPicker";

describe("AllowedModelsPicker logic", () => {
  it("validates allowed model rules", () => {
    expect(validateModelRule("*")).toEqual({ value: "*" });
    expect(validateModelRule("aliyun/*")).toEqual({ value: "aliyun/*" });
    expect(validateModelRule("aliyun/cosyvoice-v3-flash")).toEqual({
      value: "aliyun/cosyvoice-v3-flash",
    });
    expect(validateModelRule("aliyun*").error).toBeTruthy();
    expect(validateModelRule("aliyun/*/flash").error).toBeTruthy();
    expect(validateModelRule("bad model").error).toBeTruthy();
    expect(validateModelRule("   ").error).toBeTruthy();
  });

  it("normalizes stored empty list to wildcard all", () => {
    expect(normalizeStoredAllowedModels([])).toEqual(["*"]);
    expect(normalizeStoredAllowedModels(undefined)).toEqual(["*"]);
    expect(normalizeStoredAllowedModels(["aliyun/*", "*"])).toEqual(["*"]);
    expect(normalizeStoredAllowedModels(["aliyun/cosyvoice-v3-flash"])).toEqual([
      "aliyun/cosyvoice-v3-flash",
    ]);
  });

  it("switches out of * when selecting a provider wildcard or single model", () => {
    expect(toggleProviderWildcard(["*"], "aliyun", ["aliyun/cosyvoice-v3-flash"], true)).toEqual([
      "aliyun/*",
    ]);
    expect(toggleSingleModel(["*"], "aliyun/cosyvoice-v3-flash", true)).toEqual([
      "aliyun/cosyvoice-v3-flash",
    ]);
    expect(toggleAllModels(true)).toEqual(["*"]);
    expect(toggleAllModels(false)).toEqual([]);
  });

  it("deduplicates child models when enabling provider wildcard and supports multi-select", () => {
    const step1 = toggleSingleModel([], "aliyun/cosyvoice-v3-flash", true);
    const step2 = toggleSingleModel(step1, "volcengine/seed-tts", true);
    expect(step2).toEqual(["aliyun/cosyvoice-v3-flash", "volcengine/seed-tts"]);

    const step3 = toggleProviderWildcard(
      step2,
      "aliyun",
      ["aliyun/cosyvoice-v3-flash", "aliyun/cosyvoice-v3-plus"],
      true,
    );
    expect(step3).toEqual(["volcengine/seed-tts", "aliyun/*"]);

    const step4 = addRule(step3, "aliyun-sg/*");
    expect(step4.error).toBeUndefined();
    expect(step4.next).toEqual(["volcengine/seed-tts", "aliyun/*", "aliyun-sg/*"]);

    expect(removeRule(step4.next, "aliyun/*")).toEqual(["volcengine/seed-tts", "aliyun-sg/*"]);
  });

  it("collapses to [*] when adding * manually", () => {
    const res = addRule(["aliyun/*"], "*");
    expect(res.error).toBeUndefined();
    expect(res.next).toEqual(["*"]);
  });
});
