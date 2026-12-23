// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api, type ModelView } from "../../lib/api";
import { VoicePanel } from "./VoicePanel";

let dispose: (() => void) | undefined;
let host: HTMLDivElement | undefined;

function makeModel(overrides: Partial<ModelView> = {}): ModelView {
  return {
    model_id: "cosyvoice-v3-flash",
    public_id: "aliyun/cosyvoice-v3-flash",
    display_name: "CosyVoice v3 Flash",
    operation: "tts",
    is_custom: false,
    enabled: true,
    modes: ["ws", "duplex"],
    audio: {
      formats: ["mp3", "wav"],
      default: { format: "mp3", sample_rate: 24000, channels: 1 },
    },
    voice_policy: "selected",
    default_voice: "longanyang",
    enabled_voices: ["longanyang"],
    custom_voices: [],
    voices: [
      {
        id: "longanyang",
        name: "龙安洋",
        languages: ["zh"],
        gender: "male",
        enabled: true,
        is_default: true,
      },
      {
        id: "longxiaochun_v3",
        name: "龙小淳",
        languages: ["zh", "en"],
        gender: "female",
        enabled: false,
        is_default: false,
      },
      {
        id: "longwan_v3",
        name: "龙婉",
        languages: ["zh"],
        gender: "female",
        enabled: false,
        is_default: false,
      },
    ],
    ...overrides,
  };
}

function mount(model: ModelView = makeModel()) {
  const onUpdated = vi.fn().mockResolvedValue(undefined);
  host = document.createElement("div");
  document.body.appendChild(host);
  dispose = render(
    () => (
      <VoicePanel
        providerId="aliyun"
        providerEnabled={true}
        configured={true}
        canSyncVoices={false}
        model={model}
        onUpdated={onUpdated}
      />
    ),
    host,
  );
  return { host, onUpdated };
}

afterEach(() => {
  dispose?.();
  dispose = undefined;
  host?.remove();
  host = undefined;
  vi.restoreAllMocks();
});

describe("VoicePanel 100% manual save, select-all toggle & virtualization", () => {
  it("stages checkbox changes locally and only calls upsertModel on manual save", async () => {
    const upsertSpy = vi.spyOn(api, "upsertModel").mockResolvedValue({ model: {}, snapshot_version: 1 });
    const { host: el, onUpdated } = mount();

    const saveBtn = () =>
      Array.from(el.querySelectorAll("button")).find((b) =>
        b.textContent?.trim().startsWith("保存"),
      )!;
    const resetBtn = () =>
      Array.from(el.querySelectorAll("button")).find((b) => b.textContent?.trim() === "重置")!;

    expect(saveBtn().textContent?.trim()).toBe("保存 (1)");
    expect(saveBtn().disabled).toBe(true);
    expect(resetBtn().disabled).toBe(true);

    // Check second voice -> staged locally, no API call yet
    const secondCb = el.querySelector<HTMLElement>('[aria-label="启用音色 龙小淳"]')!;
    secondCb.click();
    await Promise.resolve();

    expect(upsertSpy).not.toHaveBeenCalled();
    expect(saveBtn().textContent?.trim()).toBe("保存 (2)");
    expect(saveBtn().disabled).toBe(false);
    expect(resetBtn().disabled).toBe(false);

    // Reset reverts staged change without calling API
    resetBtn().click();
    await Promise.resolve();
    expect(saveBtn().textContent?.trim()).toBe("保存 (1)");
    expect(saveBtn().disabled).toBe(true);
    expect(upsertSpy).not.toHaveBeenCalled();

    // Check again and click manual save
    secondCb.click();
    await Promise.resolve();
    saveBtn().click();
    await Promise.resolve();

    expect(upsertSpy).toHaveBeenCalledTimes(1);
    expect(upsertSpy).toHaveBeenCalledWith(
      "aliyun",
      expect.objectContaining({
        model_id: "cosyvoice-v3-flash",
        voice_policy: "selected",
        enabled_voices: ["longanyang", "longxiaochun_v3"],
      }),
    );
    expect(onUpdated).toHaveBeenCalledTimes(1);
  });

  it("does not auto-save when switching policy to 全部音色 or picking a new default voice", async () => {
    const upsertSpy = vi.spyOn(api, "upsertModel").mockResolvedValue({ model: {}, snapshot_version: 1 });
    const { host: el } = mount();

    const allPolicyBtn = Array.from(el.querySelectorAll("button")).find(
      (b) => b.textContent?.trim() === "全部音色",
    )!;
    const saveBtn = () =>
      Array.from(el.querySelectorAll("button")).find((b) =>
        b.textContent?.trim().startsWith("保存"),
      )!;

    // Switch policy from selected -> all: staged only, NO API call
    allPolicyBtn.click();
    await Promise.resolve();
    expect(upsertSpy).not.toHaveBeenCalled();
    expect(saveBtn().textContent?.trim()).toBe("保存");
    expect(saveBtn().disabled).toBe(false);

    // Pick a different default voice in all mode: staged only, NO API call
    const pickerBtn = el.querySelector<HTMLButtonElement>('button[aria-label="默认音色"]')!;
    pickerBtn.click();
    await Promise.resolve();
    const voiceOpt = Array.from(el.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("longxiaochun_v3"),
    )!;
    voiceOpt.click();
    await Promise.resolve();
    expect(upsertSpy).not.toHaveBeenCalled();

    // Commit explicitly via 保存
    saveBtn().click();
    await Promise.resolve();
    expect(upsertSpy).toHaveBeenCalledTimes(1);
    expect(upsertSpy).toHaveBeenCalledWith(
      "aliyun",
      expect.objectContaining({
        voice_policy: "all",
        default_voice: "longxiaochun_v3",
      }),
    );
  });

  it("switches 全选 button to 取消全选 when all visible voices are checked, and clears on click", async () => {
    const upsertSpy = vi.spyOn(api, "upsertModel").mockResolvedValue({ model: {}, snapshot_version: 1 });
    const { host: el } = mount();

    const findToggleAllBtn = () =>
      Array.from(el.querySelectorAll("button")).find(
        (b) => b.textContent?.trim() === "全选" || b.textContent?.trim() === "取消全选",
      )!;
    const saveBtn = () =>
      Array.from(el.querySelectorAll("button")).find((b) =>
        b.textContent?.trim().startsWith("保存"),
      )!;

    expect(findToggleAllBtn().textContent?.trim()).toBe("全选");

    // Click 全选 -> all 3 voices selected, button flips to 取消全选
    findToggleAllBtn().click();
    await Promise.resolve();

    expect(findToggleAllBtn().textContent?.trim()).toBe("取消全选");
    expect(saveBtn().textContent?.trim()).toBe("保存 (3)");
    expect(upsertSpy).not.toHaveBeenCalled();

    // Click 取消全选 -> all 3 voices unchecked, button flips back to 全选
    findToggleAllBtn().click();
    await Promise.resolve();

    expect(findToggleAllBtn().textContent?.trim()).toBe("全选");
    expect(saveBtn().textContent?.trim()).toBe("保存 (0)");
    expect(upsertSpy).not.toHaveBeenCalled();
  });

  it("virtualizes large voice catalogs (1200 voices) without mounting all rows or options", async () => {
    const manyVoices = Array.from({ length: 1200 }, (_, i) => ({
      id: `voice_${i}`,
      name: `音色 ${i}`,
      languages: ["zh"],
      gender: i % 2 === 0 ? "female" : "male",
      enabled: i === 0,
      is_default: i === 0,
    }));

    const { host: el } = mount(
      makeModel({
        voices: manyVoices,
        enabled_voices: ["voice_0"],
        default_voice: "voice_0",
      }),
    );

    // Only a small viewport window is mounted in DOM (not 1200 checkboxes)
    const mountedCheckboxes = el.querySelectorAll('input[type="checkbox"]');
    expect(mountedCheckboxes.length).toBeGreaterThan(0);
    expect(mountedCheckboxes.length).toBeLessThan(40);
    expect(el.querySelectorAll("option").length).toBe(0);

    // Select all 1200 voices -> flips to 取消全选 and updates count to 1200
    const toggleAllBtn = () =>
      Array.from(el.querySelectorAll("button")).find(
        (b) => b.textContent?.trim() === "全选" || b.textContent?.trim() === "取消全选",
      )!;
    const saveBtn = () =>
      Array.from(el.querySelectorAll("button")).find((b) =>
        b.textContent?.trim().startsWith("保存"),
      )!;

    toggleAllBtn().click();
    await Promise.resolve();
    expect(toggleAllBtn().textContent?.trim()).toBe("取消全选");
    expect(saveBtn().textContent?.trim()).toBe("保存 (1200)");

    // Open default voice studio picker -> capped at <= 60 visible items
    const pickerBtn = el.querySelector<HTMLButtonElement>('button[aria-label="默认音色"]')!;
    pickerBtn.click();
    await Promise.resolve();
    expect(el.textContent).toContain("60 / 1200");
  });
});
