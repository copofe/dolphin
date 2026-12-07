export function wrapPlayable(
  bytes: ArrayBuffer[],
  format: string,
  rate: number,
  channels: number,
) {
  if (!["pcm", "mulaw", "alaw"].includes(format))
    return new Blob(bytes, {
      type: format === "mp3" ? "audio/mpeg" : "audio/" + format,
    });
  const n = bytes.reduce((a, b) => a + b.byteLength, 0),
    header = new ArrayBuffer(44),
    view = new DataView(header),
    bits = format === "pcm" ? 16 : 8;
  const word = (at: number, v: string) =>
    [...v].forEach((c, i) => view.setUint8(at + i, c.charCodeAt(0)));
  word(0, "RIFF");
  view.setUint32(4, 36 + n, true);
  word(8, "WAVE");
  word(12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, format === "pcm" ? 1 : format === "alaw" ? 6 : 7, true);
  view.setUint16(22, channels, true);
  view.setUint32(24, rate, true);
  view.setUint32(28, (rate * channels * bits) / 8, true);
  view.setUint16(32, (channels * bits) / 8, true);
  view.setUint16(34, bits, true);
  word(36, "data");
  view.setUint32(40, n, true);
  return new Blob([header, ...bytes], { type: "audio/wav" });
}
