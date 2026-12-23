import { describe, expect, it } from "vitest";
import {
  decodeALawSample,
  decodeMuLawSample,
  formatFromContentType,
  parseWavStreamHeader,
} from "./streamPlayer";
import { wrapPlayable } from "./wrapPlayable";

describe("streamPlayer helpers", () => {
  it("parses streaming WAV header across fragmented chunks", async () => {
    const pcm = new Int16Array([0, 16384, -16384, 32767]).buffer;
    const wavBlob = wrapPlayable([pcm], "pcm", 24000, 1);
    const full = new Uint8Array(await wavBlob.arrayBuffer());

    // Partial header (< 44 bytes) returns null so player waits for next chunk
    expect(parseWavStreamHeader(full.subarray(0, 20))).toBeNull();

    // Complete header locates exact dataOffset (44) and audio metadata
    const parsed = parseWavStreamHeader(full);
    expect(parsed).toEqual({
      audioFormat: 1,
      channels: 1,
      sampleRate: 24000,
      bitsPerSample: 16,
      dataOffset: 44,
    });
  });

  it("maps HTTP Content-Type headers to stream formats", () => {
    expect(formatFromContentType("audio/mpeg", "wav")).toBe("mp3");
    expect(formatFromContentType("audio/wav", "mp3")).toBe("wav");
    expect(formatFromContentType("audio/pcm; rate=24000", "mp3")).toBe("pcm");
    expect(formatFromContentType("application/octet-stream", "mp3")).toBe("mp3");
  });

  it("decodes G.711 mu-law and A-law samples into [-1, 1] range", () => {
    for (const byte of [0x00, 0x55, 0x7f, 0x80, 0xd5, 0xff]) {
      const mu = decodeMuLawSample(byte);
      const al = decodeALawSample(byte);
      expect(mu).toBeGreaterThanOrEqual(-1);
      expect(mu).toBeLessThanOrEqual(1);
      expect(al).toBeGreaterThanOrEqual(-1);
      expect(al).toBeLessThanOrEqual(1);
    }
  });
});
