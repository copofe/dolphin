// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api, type ProviderDetail } from "../../lib/api";

vi.mock("@solidjs/router", () => ({
  useNavigate: () => vi.fn(),
}));

import { ProviderEditor } from "./ProviderEditor";

let dispose: (() => void) | undefined;
let host: HTMLDivElement | undefined;

function makeDetail(): ProviderDetail {
  return {
    provider: {
      id: "aliyun",
      driver_id: "aliyun",
      name: "阿里云",
      enabled: true,
      region: "cn-shanghai",
      base_url: "",
      settings: {},
    },
    manifest: {
      id: "aliyun",
      name: "阿里云 DashScope",
      category: "cloud",
      endpoint_mode: "optional",
      regions: [
        { id: "cn-shanghai", label: "华东2（上海）" },
        { id: "ap-southeast-1", label: "新加坡" },
      ],
      capabilities: {
        streaming_tts: true,
        duplex_tts: true,
        realtime_asr: true,
        dynamic_models: false,
        dynamic_voices: false,
      },
      config_schema: [
        { key: "api_key", label: "API Key", type: "secret", required: true, scope: "account" },
      ],
      static_models: [{ model_id: "cosyvoice-v3-plus" }],
    } as unknown as ProviderDetail["manifest"],
    saved: true,
    configured: true,
    accounts: [
      {
        id: "acct_1",
        provider_id: "aliyun",
        name: "主账号",
        enabled: true,
        priority: 1,
        rpm_limit: 120,
        max_concurrent: 20,
        fingerprint: "fp_1",
        configured_secrets: ["api_key"],
        config: {},
      },
    ],
    models: [
      {
        model_id: "cosyvoice-v3-plus",
        public_id: "aliyun/cosyvoice-v3-plus",
        display_name: "CosyVoice v3 Plus",
        operation: "tts",
        is_custom: false,
        enabled: true,
        recommended: true,
        modes: ["ws", "duplex"],
        audio: {
          formats: ["mp3"],
          default: { format: "mp3", sample_rate: 24000, channels: 1 },
        },
        voice_policy: "all",
        default_voice: "longxiaochun_v3",
        enabled_voices: [],
        custom_voices: [],
        voices: [
          {
            id: "longxiaochun_v3",
            name: "龙小淳",
            languages: ["zh"],
            gender: "female",
            enabled: true,
            is_default: true,
          },
        ],
      },
      {
        model_id: "cosyvoice-v2",
        public_id: "aliyun/cosyvoice-v2",
        display_name: "CosyVoice v2",
        operation: "tts",
        is_custom: false,
        enabled: false,
        modes: ["ws"],
        audio: {
          formats: ["mp3"],
          default: { format: "mp3", sample_rate: 24000, channels: 1 },
        },
        voice_policy: "selected",
        default_voice: "",
        enabled_voices: [],
        custom_voices: [],
        voices: [],
      },
    ],
  };
}

async function flush() {
  await Promise.resolve();
  await new Promise((r) => setTimeout(r, 0));
  await Promise.resolve();
}

function mount(detail: ProviderDetail = makeDetail()) {
  const getSpy = vi.spyOn(api, "getProvider").mockResolvedValue(detail);
  vi.spyOn(api, "concurrency").mockResolvedValue({
    active: {},
    accounts: [],
    status: {},
    current: 0,
    peak: 0,
    rejected: 0,
  });
  const refreshList = vi.fn().mockResolvedValue(undefined);
  host = document.createElement("div");
  document.body.appendChild(host);
  dispose = render(
    () => <ProviderEditor selectedId="aliyun" refreshList={refreshList} />,
    host,
  );
  return { host, getSpy, refreshList };
}

afterEach(() => {
  dispose?.();
  dispose = undefined;
  host?.remove();
  host = undefined;
  vi.restoreAllMocks();
});

describe("ProviderEditor fixed 3-column layout & 100% manual save", () => {
  it("keeps top-right actions and model list stable while switching right inspector 账号 | 连接", async () => {
    const { host: el } = mount();
    await flush();

    // Center models + top-right actions are rendered
    expect(el.textContent).toContain("CosyVoice v3 Plus");
    expect(el.textContent).toContain("重载目录");
    expect(el.textContent).toContain("自定义模型");

    // Right inspector defaults to 账号 tab showing account card
    expect(el.textContent).toContain("主账号");
    expect(el.textContent).toContain("添加账号");

    // Switch right inspector to 连接 tab
    const connTab = el.querySelector<HTMLButtonElement>("#provider-inspector-tab-connection")!;
    connTab.click();
    await flush();

    // Center models & top-right actions are completely unchanged
    expect(el.textContent).toContain("CosyVoice v3 Plus");
    expect(el.textContent).toContain("重载目录");
    expect(el.textContent).toContain("自定义模型");

    // Right inspector now displays connection form & manual save button
    expect(el.textContent).toContain("启用供应商");
    expect(el.textContent).toContain("保存连接");
  });

  it("stages model switch toggles locally and commits only on 保存变更", async () => {
    const upsertModelSpy = vi
      .spyOn(api, "upsertModel")
      .mockResolvedValue({ model: {}, snapshot_version: 1 });
    const { host: el } = mount();
    await flush();

    const toggleV2 = el.querySelector<HTMLElement>('[aria-label="启用模型 CosyVoice v2"]')!;
    toggleV2.click();
    await flush();

    // No immediate auto-save call
    expect(upsertModelSpy).not.toHaveBeenCalled();
    expect(el.textContent).toContain("1 项模型开关变更未保存");
    expect(el.textContent).toContain("待保存");

    // Reset clears staged change without calling API
    const resetBtn = Array.from(el.querySelectorAll("button")).find(
      (b) => b.textContent?.trim() === "重置",
    )!;
    resetBtn.click();
    await flush();
    expect(el.textContent).not.toContain("项模型开关变更未保存");
    expect(upsertModelSpy).not.toHaveBeenCalled();

    // Toggle again and commit via 保存变更
    toggleV2.click();
    await flush();
    const saveChangesBtn = Array.from(el.querySelectorAll("button")).find(
      (b) => b.textContent?.trim() === "保存变更",
    )!;
    saveChangesBtn.click();
    await flush();

    expect(upsertModelSpy).toHaveBeenCalledTimes(1);
    expect(upsertModelSpy).toHaveBeenCalledWith(
      "aliyun",
      expect.objectContaining({
        model_id: "cosyvoice-v2",
        enabled: true,
        voice_policy: "all",
      }),
    );
  });

  it("stages connection edits and provider enabled toggle until clicking 保存连接", async () => {
    const upsertProviderSpy = vi
      .spyOn(api, "upsertProvider")
      .mockResolvedValue({ provider: {} } as never);
    const { host: el } = mount();
    await flush();

    const connTab = el.querySelector<HTMLButtonElement>("#provider-inspector-tab-connection")!;
    connTab.click();
    await flush();

    const saveConnBtn = () =>
      Array.from(el.querySelectorAll("button")).find((b) => b.textContent?.trim() === "保存连接")!;

    expect(saveConnBtn().disabled).toBe(true);

    // Toggle 启用供应商 -> staged locally, NO API call
    const enabledSwitch = el.querySelector<HTMLElement>('[aria-label="启用供应商"]')!;
    enabledSwitch.click();
    await flush();

    expect(upsertProviderSpy).not.toHaveBeenCalled();
    expect(saveConnBtn().disabled).toBe(false);

    // Click 保存连接 -> commits once
    saveConnBtn().click();
    await flush();

    expect(upsertProviderSpy).toHaveBeenCalledTimes(1);
    expect(upsertProviderSpy).toHaveBeenCalledWith(
      "aliyun",
      expect.objectContaining({
        driver_id: "aliyun",
        enabled: false,
      }),
    );
  });

  it("keeps voices column collapsed by default, expands inline on clicking 音色, and collapses on ×", async () => {
    const { host: el } = mount();
    await flush();

    // Collapsed by default (2-column content: Models | 账号/连接)
    expect(el.querySelector('[aria-label="收起音色列表"]')).toBeNull();
    expect(el.textContent).not.toContain("全部音色");

    // Click 音色 on CosyVoice v3 Plus -> inline voices pane expands (no modal/dialog)
    const voiceBtn = el.querySelector<HTMLButtonElement>('[aria-label="配置音色 CosyVoice v3 Plus"]')!;
    expect(voiceBtn.getAttribute("aria-expanded")).toBe("false");
    voiceBtn.click();
    await flush();

    expect(voiceBtn.getAttribute("aria-expanded")).toBe("true");
    expect(el.querySelector('[aria-label="收起音色列表"]')).not.toBeNull();
    expect(el.textContent).toContain("全部音色");
    expect(el.textContent).toContain("龙小淳");
    expect(el.querySelector('[role="dialog"]')).toBeNull();

    // Collapse via × button
    el.querySelector<HTMLButtonElement>('[aria-label="收起音色列表"]')!.click();
    await flush();

    expect(voiceBtn.getAttribute("aria-expanded")).toBe("false");
    expect(el.querySelector('[aria-label="收起音色列表"]')).toBeNull();
    expect(el.textContent).not.toContain("全部音色");
  });
});
