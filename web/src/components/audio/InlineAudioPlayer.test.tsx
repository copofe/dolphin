// @vitest-environment happy-dom
import { describe, expect, it } from "vitest";
import { render } from "@solidjs/web";
import { wrapPlayable } from "../../lib/audio/wrapPlayable";
import type { LivePlaybackSource } from "../../lib/audio/streamPlayer";
import { InlineAudioPlayer } from "./InlineAudioPlayer";

function createFakeLivePlayer(currentTime: number, duration: number) {
  let playing = true;
  let rate = 1;
  let stopped = false;
  const listeners = new Set<(next: boolean) => void>();
  const source: LivePlaybackSource = {
    get isPlaying() {
      return playing;
    },
    getPlaybackPosition() {
      return { currentTime, duration };
    },
    setPlaybackRate(nextRate) {
      rate = nextRate;
    },
    stop() {
      stopped = true;
      playing = false;
      for (const l of listeners) l(false);
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  return {
    source,
    getRate: () => rate,
    isStopped: () => stopped,
  };
}

describe("InlineAudioPlayer", () => {
  it("renders compact wave-free scrubber, speed cycle, download, meta, and action slot", async () => {
    const blob = wrapPlayable([new Uint8Array(3200).buffer], "pcm", 16000, 1);
    const host = document.createElement("div");
    document.body.appendChild(host);
    const dispose = render(
      () => (
        <InlineAudioPlayer
          blob={blob}
          active
          format="wav"
          meta="#1 · CosyVoice v3 Plus · 龙小淳 · 186 ms · WAV 16 kHz"
          action={<button type="button">回填参数</button>}
        />
      ),
      host,
    );

    const html = host.innerHTML;
    expect(html).toContain('type="range"');
    expect(html).toContain("studio-range");
    expect(html).toContain('aria-label="播放音频"');
    expect(html).toContain('aria-label="下载音频"');
    expect(html).toContain("1.0×");
    expect(html).toContain("#1 · CosyVoice v3 Plus · 龙小淳 · 186 ms · WAV 16 kHz");
    expect(html).toContain("回填参数");

    // Click speed button cycles 1.0× -> 1.25×
    const speedBtn = host.querySelector<HTMLButtonElement>('button[title="切换播放倍速"]')!;
    speedBtn.click();
    await Promise.resolve();
    expect(speedBtn.textContent).toBe("1.25×");

    dispose();
    host.remove();
  });

  it("subscribes to LivePlaybackSource, forwards speed changes, and stops live playback cleanly", async () => {
    let onStopCalled = false;
    const fake = createFakeLivePlayer(3, 8);
    const host = document.createElement("div");
    document.body.appendChild(host);
    const dispose = render(
      () => (
        <InlineAudioPlayer
          active
          liveStreaming
          livePlayer={fake.source}
          onStopLive={() => {
            onStopCalled = true;
          }}
          meta="#1 · Qwen-Audio · Coco Li · 706 ms · MP3 · 125.8 KB"
        />
      ),
      host,
    );

    await Promise.resolve();
    expect(host.innerHTML).toContain("0:03 / 0:08");

    const speedBtn = host.querySelector<HTMLButtonElement>('button[title="切换播放倍速"]')!;
    speedBtn.click();
    await Promise.resolve();
    expect(fake.getRate()).toBe(1.25);

    const btn = host.querySelector<HTMLButtonElement>('button[aria-label="暂停音频"]')!;
    expect(btn).not.toBeNull();
    btn.click();
    expect(fake.isStopped()).toBe(true);
    expect(onStopCalled).toBe(true);

    dispose();
    host.remove();
  });
});
