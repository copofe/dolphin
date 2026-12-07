import { expect, it } from "vitest";
import { wrapPlayable } from "./wrapPlayable";

it.each([
  ["pcm", 1, 16000, 2, 16],
  ["mulaw", 7, 8000, 1, 8],
  ["alaw", 6, 8000, 2, 8],
] as const)("encodes a 44-byte %s WAV header and preserves every byte", async (format, code, rate, channels, bits) => {
  const parts = [new Uint8Array([0x01, 0x7f, 0x80, 0xff]), new Uint8Array([0x22, 0x99, 0x42, 0x00])];
  const blob = wrapPlayable(parts.map((part) => part.buffer), format, rate, channels);
  const bytes = await blob.arrayBuffer();
  const view = new DataView(bytes);
  const text = (offset: number) => new TextDecoder().decode(bytes.slice(offset, offset + 4));
  expect(blob.type).toBe("audio/wav");
  expect(bytes.byteLength).toBe(52);
  expect([0, 8, 12, 36].map(text)).toEqual(["RIFF", "WAVE", "fmt ", "data"]);
  expect([4, 16, 24, 28, 40].map((offset) => view.getUint32(offset, true))).toEqual(
    [44, 16, rate, rate * channels * bits / 8, 8],
  );
  expect([20, 22, 32, 34].map((offset) => view.getUint16(offset, true))).toEqual(
    [code, channels, channels * bits / 8, bits],
  );
  expect([...new Uint8Array(bytes, 44)]).toEqual([...parts[0], ...parts[1]]);
});

it("leaves an existing MP3 container intact", async () => {
  const bytes = new Uint8Array([0xff, 0xfb, 0x90, 0x64]);
  const blob = wrapPlayable([bytes.buffer], "mp3", 44100, 2);
  expect(blob.type).toBe("audio/mpeg");
  expect(new Uint8Array(await blob.arrayBuffer())).toEqual(bytes);
});
