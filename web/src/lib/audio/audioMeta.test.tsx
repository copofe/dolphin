import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { ThemeProvider, TooltipProvider } from "../../ui";
import {
  formatByteSize,
  formatChannels,
  formatSampleRate,
  formatTimecode,
  inferAudioExtension,
  inspectAudioBlob,
} from "./audioMeta";
import { WaveformPlayer } from "./WaveformPlayer";
import { wrapPlayable } from "./wrapPlayable";

vi.mock("../api/index", () => ({ show: String }));

describe("audioMeta utilities", () => {
  it("formats timecodes, byte sizes, sample rates, and channels", () => {
    expect(formatTimecode(0)).toBe("00:00");
    expect(formatTimecode(5.9)).toBe("00:05");
    expect(formatTimecode(65)).toBe("01:05");
    expect(formatTimecode(3661)).toBe("1:01:01");
    expect(formatTimecode(Number.NaN)).toBe("00:00");
    expect(formatTimecode(-4)).toBe("00:00");

    expect(formatByteSize(512)).toBe("512 B");
    expect(formatByteSize(3200)).toBe("3.1 KB");
    expect(formatByteSize(2 * 1024 * 1024)).toBe("2.00 MB");

    expect(formatSampleRate(16000)).toBe("16 kHz");
    expect(formatSampleRate(44100)).toBe("44.1 kHz");
    expect(formatSampleRate(800)).toBe("800 Hz");

    expect(formatChannels(1)).toBe("Mono");
    expect(formatChannels(2)).toBe("Stereo");
    expect(formatChannels(4)).toBe("4 ch");

    expect(inferAudioExtension("audio/mpeg")).toBe("mp3");
    expect(inferAudioExtension("audio/ogg")).toBe("ogg");
    expect(inferAudioExtension("application/octet-stream", "pcm")).toBe("wav");
    expect(inferAudioExtension("application/octet-stream", "flac")).toBe("flac");
  });

  it("extracts RIFF/WAVE header metadata from wrapPlayable blobs", async () => {
    // 1 second of 16kHz 16-bit stereo PCM = 64000 bytes
    const pcm = new Uint8Array(64000);
    const wavBlob = wrapPlayable([pcm.buffer], "pcm", 16000, 2);
    const wavMeta = await inspectAudioBlob(wavBlob);
    expect(wavMeta).toMatchObject({
      formatLabel: "WAV",
      codecLabel: "PCM",
      sampleRate: 16000,
      channels: 2,
      bitsPerSample: 16,
      extension: "wav",
      estimatedDuration: 1,
    });

    const mulawBlob = wrapPlayable([new Uint8Array(8000).buffer], "mulaw", 8000, 1);
    const mulawMeta = await inspectAudioBlob(mulawBlob);
    expect(mulawMeta).toMatchObject({
      formatLabel: "WAV",
      codecLabel: "μ-Law",
      sampleRate: 8000,
      channels: 1,
      bitsPerSample: 8,
      estimatedDuration: 1,
    });

    const mp3Blob = wrapPlayable([new Uint8Array([0xff, 0xfb, 0x90, 0x64]).buffer], "mp3", 44100, 2);
    const mp3Meta = await inspectAudioBlob(mp3Blob);
    expect(mp3Meta).toMatchObject({
      formatLabel: "MP3",
      extension: "mp3",
      sizeBytes: 4,
    });
  });
});

describe("WaveformPlayer studio rendering", () => {
  it("renders studio transport controls, speed selector, metadata pills, and skeleton", () => {
    const blob = wrapPlayable([new Uint8Array(3200).buffer], "pcm", 16000, 1);
    const html = renderToStaticMarkup(
      <ThemeProvider>
        <TooltipProvider>
          <WaveformPlayer
            blob={blob}
            title="语音合成输出"
            format="pcm"
            sampleRate={16000}
            channels={1}
          />
        </TooltipProvider>
      </ThemeProvider>,
    );
    expect(html).toContain("语音合成输出");
    expect(html).toContain("PCM");
    expect(html).toContain("16 kHz");
    expect(html).toContain("Mono");
    expect(html).toContain("animate-pulse");
    expect(html).toContain('aria-label="播放或暂停音频"');
    expect(html).toContain("00:00");
    expect(html).toContain('role="group" aria-label="播放倍速"');
    expect(html).toContain("0.75×");
    expect(html).toContain("1×");
    expect(html).toContain("1.25×");
    expect(html).toContain("1.5×");
    expect(html).toContain('aria-label="静音"');
    expect(html).toContain('aria-label="下载音频"');
  });

  it("includes hidden media element when nativeControls is enabled", () => {
    const blob = new Blob([new Uint8Array(128)], { type: "audio/mpeg" });
    const html = renderToStaticMarkup(
      <ThemeProvider>
        <TooltipProvider>
          <WaveformPlayer blob={blob} nativeControls />
        </TooltipProvider>
      </ThemeProvider>,
    );
    expect(html).toContain("音色试听");
    expect(html).toContain("<audio");
  });
});
