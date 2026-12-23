// Clean [400ms] / [1.5s] pause-chip parsing & standard SSML <break/> serialization.

export type SpeechTextPart =
  | { type: "text"; value: string }
  | { type: "pause"; label: string; duration: string };

const PAUSE_TOKEN_RE = /\[(\d+(?:\.\d+)?(?:ms|s))\]/gi;

export function hasPauseTokens(text: string): boolean {
  PAUSE_TOKEN_RE.lastIndex = 0;
  return PAUSE_TOKEN_RE.test(text);
}

export function parseSpeechParts(text: string): SpeechTextPart[] {
  const parts: SpeechTextPart[] = [];
  PAUSE_TOKEN_RE.lastIndex = 0;
  let lastIndex = 0;
  for (const match of text.matchAll(PAUSE_TOKEN_RE)) {
    const idx = match.index ?? 0;
    if (idx > lastIndex) {
      parts.push({ type: "text", value: text.slice(lastIndex, idx) });
    }
    const duration = match[1].toLowerCase();
    parts.push({ type: "pause", label: `[${duration}]`, duration });
    lastIndex = idx + match[0].length;
  }
  if (lastIndex < text.length) {
    parts.push({ type: "text", value: text.slice(lastIndex) });
  }
  return parts;
}

function escapeXML(text: string): string {
  return text
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;");
}

/**
 * Converts clean composer text with optional `[400ms]` pause chips into the
 * wire payload sent to Dolphin's gateway.
 * - In plain text mode: when pause chips exist and the model supports SSML,
 *   wraps the payload cleanly as standard `<speak>...<break time="400ms"/>...</speak>`.
 * - In explicit SSML mode: replaces any inline `[400ms]` shorthand with `<break time="400ms"/>`.
 */
export function serializeSpeechInput(
  rawText: string,
  requestedFormat: "text" | "ssml",
  supportsSSML: boolean,
): { input: string; inputFormat: "text" | "ssml" } {
  if (requestedFormat === "ssml" && supportsSSML) {
    const expanded = rawText.replace(
      PAUSE_TOKEN_RE,
      (_, dur: string) => `<break time="${dur.toLowerCase()}"/>`,
    );
    return { input: expanded, inputFormat: "ssml" };
  }

  if (supportsSSML && hasPauseTokens(rawText)) {
    const body = parseSpeechParts(rawText)
      .map((part) =>
        part.type === "pause"
          ? `<break time="${part.duration}"/>`
          : escapeXML(part.value),
      )
      .join("");
    return { input: `<speak>${body}</speak>`, inputFormat: "ssml" };
  }

  if (!supportsSSML && hasPauseTokens(rawText)) {
    const stripped = rawText.replace(PAUSE_TOKEN_RE, " ").replace(/\s{2,}/g, " ").trim();
    return { input: stripped, inputFormat: "text" };
  }

  return { input: rawText, inputFormat: "text" };
}
