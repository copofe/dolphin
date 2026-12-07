export interface TTSCodegenInput {
  baseUrl?: string;
  model: string;
  voice?: string;
  input: string;
  format?: string;
  speed?: number;
  instructions?: string;
  language?: string;
  extra?: Record<string, unknown>;
}

export interface ASRCodegenInput {
  baseUrl?: string;
  model: string;
  language?: string;
  prompt?: string;
  responseFormat?: string;
  extra?: Record<string, unknown>;
}

function cleanExtra(extra?: Record<string, unknown>): Record<string, unknown> {
  if (!extra) return {};
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(extra)) {
    if (v !== undefined && v !== "" && v !== null) {
      out[k] = v;
    }
  }
  return out;
}

export function generateTTSCode(opts: TTSCodegenInput) {
  const base = (opts.baseUrl || "http://127.0.0.1:8080/v1").replace(/\/+$/, "");
  const extra = cleanExtra(opts.extra);
  const body: Record<string, unknown> = {
    model: opts.model || "aliyun/cosyvoice-v3-plus",
    input: opts.input || "你好，欢迎使用语音网关。",
  };
  if (opts.voice) body.voice = opts.voice;
  if (opts.format) body.response_format = opts.format;
  if (opts.speed !== undefined && opts.speed !== 1) body.speed = opts.speed;
  if (opts.language) body.language = opts.language;
  if (opts.instructions) body.instructions = opts.instructions;
  if (Object.keys(extra).length > 0) body.extra = extra;

  const extraBodyParts: string[] = [];
  if (opts.language) extraBodyParts.push(`"language": ${JSON.stringify(opts.language)}`);
  if (Object.keys(extra).length > 0) {
    extraBodyParts.push(`"extra": ${JSON.stringify(extra, null, 2).replace(/\n/g, "\n        ")}`);
  }

  const python = `from openai import OpenAI

client = OpenAI(base_url=${JSON.stringify(base)}, api_key="vg_YOUR_API_KEY")

with client.audio.speech.with_streaming_response.create(
    model=${JSON.stringify(body.model)},
    voice=${JSON.stringify(opts.voice || "")},
    input=${JSON.stringify(body.input)},${
      opts.format ? `\n    response_format=${JSON.stringify(opts.format)},` : ""
    }${
      opts.speed !== undefined && opts.speed !== 1 ? `\n    speed=${opts.speed},` : ""
    }${
      opts.instructions ? `\n    instructions=${JSON.stringify(opts.instructions)},` : ""
    }${
      extraBodyParts.length > 0
        ? `\n    extra_body={\n        ${extraBodyParts.join(",\n        ")}\n    },`
        : ""
    }
) as resp:
    resp.stream_to_file("output.${opts.format || "mp3"}")`;

  const ts = `import OpenAI from "openai";
import fs from "node:fs";

const client = new OpenAI({
  baseURL: ${JSON.stringify(base)},
  apiKey: "vg_YOUR_API_KEY",
});

const resp = await client.audio.speech.create(${JSON.stringify(body, null, 2)} as any);
fs.writeFileSync("output.${opts.format || "mp3"}", Buffer.from(await resp.arrayBuffer()));`;

  const curl = `curl -sS ${base}/audio/speech \\
  -H "Authorization: Bearer vg_YOUR_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '${JSON.stringify(body)}' \\
  --output output.${opts.format || "mp3"}`;

  const wsStart = {
    type: "start",
    model: body.model,
    ...(opts.voice ? { voice: opts.voice } : {}),
    format: opts.format || "pcm",
    sample_rate: 24000,
    ...(Object.keys(extra).length > 0 ? { extra } : {}),
  };

  const ws = `const ws = new WebSocket("${base.replace(/^http/, "ws")}/audio/speech/stream", [
  "voice-gateway.v2",
  "bearer.vg_YOUR_API_KEY",
]);
ws.binaryType = "arraybuffer";
ws.onopen = () => {
  ws.send(JSON.stringify(${JSON.stringify(wsStart)}));
};
ws.onmessage = (e) => {
  if (e.data instanceof ArrayBuffer) {
    // 纯二进制音频帧（零 Base64 开销）
  } else {
    const ev = JSON.parse(e.data);
    if (ev.type === "ready") {
      ws.send(JSON.stringify({ type: "text", text: ${JSON.stringify(body.input)} }));
      ws.send(JSON.stringify({ type: "finish" }));
    }
  }
};`;

  return { python, ts, curl, ws };
}

export function generateASRCode(opts: ASRCodegenInput) {
  const base = (opts.baseUrl || "http://127.0.0.1:8080/v1").replace(/\/+$/, "");
  const model = opts.model || "openai/whisper-1";
  const extra = cleanExtra(opts.extra);

  const python = `from openai import OpenAI

client = OpenAI(base_url=${JSON.stringify(base)}, api_key="vg_YOUR_API_KEY")

with open("audio.wav", "rb") as f:
    res = client.audio.transcriptions.create(
        model=${JSON.stringify(model)},
        file=f,${opts.language ? `\n        language=${JSON.stringify(opts.language)},` : ""}${
          opts.prompt ? `\n        prompt=${JSON.stringify(opts.prompt)},` : ""
        }${
          opts.responseFormat && opts.responseFormat !== "json"
            ? `\n        response_format=${JSON.stringify(opts.responseFormat)},`
            : ""
        }${
          Object.keys(extra).length > 0
            ? `\n        extra_body={"extra": ${JSON.stringify(extra)}},`
            : ""
        }
    )
print(res)`;

  const curlParts = [
    `curl -sS ${base}/audio/transcriptions`,
    `  -H "Authorization: Bearer vg_YOUR_API_KEY"`,
    `  -F "model=${model}"`,
    `  -F "file=@audio.wav"`,
  ];
  if (opts.language) curlParts.push(`  -F "language=${opts.language}"`);
  if (opts.prompt) curlParts.push(`  -F "prompt=${opts.prompt}"`);
  if (opts.responseFormat && opts.responseFormat !== "json") {
    curlParts.push(`  -F "response_format=${opts.responseFormat}"`);
  }
  if (Object.keys(extra).length > 0) {
    curlParts.push(`  -F 'extra=${JSON.stringify(extra)}'`);
  }

  return {
    python,
    curl: curlParts.join(" \\\n"),
  };
}
