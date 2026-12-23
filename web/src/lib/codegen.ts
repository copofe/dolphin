import { resolveAudioForMode, type PartialAudioSpec } from "./audioOptions";
import { ENV_KEY_SENTINEL, TEST_KEY_PLACEHOLDER } from "./testKeyStorage";

export type CodegenAudioSpec = PartialAudioSpec;

export interface TTSCodegenInput {
  baseUrl?: string;
  apiKey?: string;
  model: string;
  voice?: string;
  defaultVoice?: string;
  input?: string;
  inputFormat?: "text" | "ssml";
  mode?: "sync" | "stream" | "duplex";
  modes?: string[];
  audioSpec?: CodegenAudioSpec;
  encoding?: "binary" | "json";
  format?: string;
  sampleRate?: number;
  channels?: number;
  speed?: number;
  defaultSpeed?: number;
  instructions?: string;
  language?: string;
  allowTranscoding?: boolean;
  extra?: Record<string, unknown>;
}

export interface ASRCodegenInput {
  baseUrl?: string;
  apiKey?: string;
  model: string;
  modes?: string[];
  language?: string;
  prompt?: string;
  timestamps?: string;
  diarize?: boolean;
  sampleRate?: number;
  channels?: number;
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

function resolveAuthSnippets(apiKey?: string) {
  const key = apiKey || TEST_KEY_PLACEHOLDER;
  if (key === ENV_KEY_SENTINEL) {
    return {
      pyImportOs: "import os\n",
      pyHeader: 'f"Bearer {os.environ[\'DOLPHIN_API_KEY\']}"',
      tsHeader: '`Bearer ${process.env.DOLPHIN_API_KEY}`',
      curlHeader: '"Authorization: Bearer ${DOLPHIN_API_KEY}"',
      wsSubprotocol: '`bearer.${process.env.DOLPHIN_API_KEY}`',
    };
  }
  return {
    pyImportOs: "",
    pyHeader: JSON.stringify(`Bearer ${key}`),
    tsHeader: JSON.stringify(`Bearer ${key}`),
    curlHeader: `"Authorization: Bearer ${key.replace(/"/g, '\\"')}"`,
    wsSubprotocol: JSON.stringify(`bearer.${key}`),
  };
}

export function toPythonLiteral(val: unknown, indent = 0): string {
  if (val === null || val === undefined) return "None";
  if (typeof val === "boolean") return val ? "True" : "False";
  if (typeof val === "number") return Number.isFinite(val) ? String(val) : "None";
  if (typeof val === "string") return JSON.stringify(val);
  const pad = " ".repeat(indent);
  const inner = " ".repeat(indent + 4);
  if (Array.isArray(val)) {
    if (val.length === 0) return "[]";
    const items = val.map((item) => toPythonLiteral(item, indent + 4));
    if (items.every((s) => !s.includes("\n")) && items.join(", ").length < 60) {
      return `[${items.join(", ")}]`;
    }
    return `[\n${items.map((s) => `${inner}${s}`).join(",\n")},\n${pad}]`;
  }
  if (typeof val === "object") {
    const entries = Object.entries(val as Record<string, unknown>).filter(
      ([, v]) => v !== undefined,
    );
    if (entries.length === 0) return "{}";
    const lines = entries.map(
      ([k, v]) => `${inner}${JSON.stringify(k)}: ${toPythonLiteral(v, indent + 4)}`,
    );
    return `{\n${lines.join(",\n")},\n${pad}}`;
  }
  return JSON.stringify(String(val));
}

function shellEscapeSingle(s: string): string {
  return s.replace(/'/g, `'\\''`);
}

export function generateTTSCode(opts: TTSCodegenInput) {
  const base = (opts.baseUrl || "http://127.0.0.1:8080/v1").replace(/\/+$/, "");
  const auth = resolveAuthSnippets(opts.apiKey);
  const extra = cleanExtra(opts.extra);
  const modes = opts.modes && opts.modes.length > 0 ? opts.modes : ["sync", "stream"];
  const supportsSync = modes.includes("sync");
  const supportsStream = modes.includes("stream");
  const supportsDuplex = modes.includes("duplex");
  const encoding = opts.encoding || "binary";
  const httpMode: "sync" | "stream" =
    (opts.mode === "stream" || (opts.mode === "duplex" && supportsStream)) &&
    supportsStream &&
    encoding !== "json"
      ? "stream"
      : supportsSync
        ? "sync"
        : "stream";
  const httpStream = httpMode === "stream";
  const httpSupported = supportsSync || supportsStream;
  const audioObj = resolveAudioForMode(
    opts.audioSpec,
    httpMode,
    opts.format,
    opts.sampleRate,
    opts.channels,
  );
  const format = String(audioObj.format || "mp3");
  const inputText = opts.input !== undefined ? opts.input : "你好，欢迎使用语音网关。";

  const includeVoice = Boolean(opts.voice && opts.voice !== opts.defaultVoice);
  const includeSpeed =
    opts.speed !== undefined &&
    (opts.defaultSpeed === undefined || opts.speed !== opts.defaultSpeed);

  const body: Record<string, unknown> = {
    model: opts.model || "volcengine/doubao-seed-tts-3.0",
    input: inputText,
    stream: httpStream,
    encoding: httpStream ? "binary" : encoding,
    audio: audioObj,
  };
  if (includeVoice && opts.voice) body.voice = opts.voice;
  if (opts.inputFormat && opts.inputFormat !== "text") body.input_format = opts.inputFormat;
  if (includeSpeed && opts.speed !== undefined) body.speed = opts.speed;
  if (opts.language) body.language = opts.language;
  if (opts.instructions) body.instructions = opts.instructions;
  if (opts.allowTranscoding) body.allow_transcoding = true;
  if (Object.keys(extra).length > 0) body.extra = extra;

  const duplexNotePy =
    opts.mode === "duplex"
      ? "# 双向分段流请使用 WS v2 标签页；以下 HTTP 示例展示同模型流式/单次调用。\n"
      : "";
  const duplexNoteTS =
    opts.mode === "duplex"
      ? "// 双向分段流请使用 WS v2 标签页；以下 HTTP 示例展示同模型流式/单次调用。\n"
      : "";

  const pyPayload = toPythonLiteral(body, 0);
  const python = !httpSupported
    ? `# 当前模型 (${body.model}) 仅支持 duplex 双向流模式，请切换到 WS v2 标签页。`
    : httpStream
      ? `${duplexNotePy}${auth.pyImportOs}import httpx

payload = ${pyPayload}

with httpx.stream(
    "POST",
    ${JSON.stringify(`${base}/audio/speech`)},
    headers={"Authorization": ${auth.pyHeader}},
    json=payload,
    timeout=60.0,
) as resp:
    resp.raise_for_status()
    with open("output.${format}", "wb") as f:
        for chunk in resp.iter_bytes():
            f.write(chunk)`
      : encoding === "json"
        ? `${duplexNotePy}${auth.pyImportOs}import base64
import httpx

payload = ${pyPayload}

resp = httpx.post(
    ${JSON.stringify(`${base}/audio/speech`)},
    headers={"Authorization": ${auth.pyHeader}},
    json=payload,
    timeout=60.0,
)
resp.raise_for_status()
data = resp.json()
with open("output.${format}", "wb") as f:
    f.write(base64.b64decode(data["audio"]))`
        : `${duplexNotePy}${auth.pyImportOs}import httpx

payload = ${pyPayload}

resp = httpx.post(
    ${JSON.stringify(`${base}/audio/speech`)},
    headers={"Authorization": ${auth.pyHeader}},
    json=payload,
    timeout=60.0,
)
resp.raise_for_status()
with open("output.${format}", "wb") as f:
    f.write(resp.content)`;

  const ts = !httpSupported
    ? `// 当前模型 (${body.model}) 仅支持 duplex 双向流模式，请切换到 WS v2 标签页。`
    : !httpStream && encoding === "json"
      ? `${duplexNoteTS}import fs from "node:fs";

const resp = await fetch(${JSON.stringify(`${base}/audio/speech`)}, {
  method: "POST",
  headers: {
    Authorization: ${auth.tsHeader},
    "Content-Type": "application/json",
  },
  body: JSON.stringify(${JSON.stringify(body, null, 2)}),
});
if (!resp.ok) throw new Error(await resp.text());
const data = await resp.json();
fs.writeFileSync("output.${format}", Buffer.from(data.audio, "base64"));`
      : `${duplexNoteTS}import fs from "node:fs";

const resp = await fetch(${JSON.stringify(`${base}/audio/speech`)}, {
  method: "POST",
  headers: {
    Authorization: ${auth.tsHeader},
    "Content-Type": "application/json",
  },
  body: JSON.stringify(${JSON.stringify(body, null, 2)}),
});
if (!resp.ok) throw new Error(await resp.text());
fs.writeFileSync("output.${format}", Buffer.from(await resp.arrayBuffer()));`;

  const curl = !httpSupported
    ? `# 当前模型 (${body.model}) 仅支持 duplex 双向流模式，请切换到 WS v2 标签页。`
    : !httpStream && encoding === "json"
      ? `curl -sS ${base}/audio/speech \\
  -H ${auth.curlHeader} \\
  -H "Content-Type: application/json" \\
  -d '${shellEscapeSingle(JSON.stringify(body))}'`
      : `curl -sS ${base}/audio/speech \\
  -H ${auth.curlHeader} \\
  -H "Content-Type: application/json" \\
  -d '${shellEscapeSingle(JSON.stringify(body))}' \\
  --output output.${format}`;

  let ws: string;
  if (!supportsStream && !supportsDuplex) {
    ws = `// 当前模型 (${body.model}) 仅声明支持 sync（非流式）模式，不支持 WebSocket 流式调用。\n// 请使用左侧 HTTP (stream: false) 示例。`;
  } else {
    const wsMode =
      opts.mode === "duplex" && supportsDuplex
        ? "duplex"
        : supportsStream
          ? "stream"
          : "duplex";
    const wsAudioObj = resolveAudioForMode(
      opts.audioSpec,
      wsMode,
      opts.format,
      opts.sampleRate,
      opts.channels,
    );
    const wsStart: Record<string, unknown> = {
      type: "start",
      model: body.model,
      mode: wsMode,
      audio: wsAudioObj,
    };
    if (includeVoice && opts.voice) wsStart.voice = opts.voice;
    if (wsMode === "stream") wsStart.input = body.input;
    if (opts.inputFormat && opts.inputFormat !== "text" && wsMode === "stream") {
      wsStart.input_format = opts.inputFormat;
    }
    if (includeSpeed && opts.speed !== undefined) wsStart.speed = opts.speed;
    if (opts.language) wsStart.language = opts.language;
    if (opts.instructions) wsStart.instructions = opts.instructions;
    if (Object.keys(extra).length > 0) wsStart.extra = extra;

    const duplexTextSample = inputText || "你好，欢迎使用语音网关。";
    const readyAction =
      wsMode === "duplex"
        ? `    if (ev.type === "ready") {
      // 双向流：可按 LLM Token 分段推送文本
      ws.send(JSON.stringify({ type: "text", text: ${JSON.stringify(duplexTextSample)} }));
      ws.send(JSON.stringify({ type: "flush" }));
      ws.send(JSON.stringify({ type: "finish" }));
    }`
        : `    if (ev.type === "ready") {
      // 单向流：input 已在 start 帧中提交，等待二进制音频帧与 done 事件
    }`;

    ws = `const ws = new WebSocket("${base.replace(/^http/, "ws")}/audio/speech/stream", [
  "dolphin.v2",
  ${auth.wsSubprotocol},
]);
ws.binaryType = "arraybuffer";
ws.onopen = () => {
  ws.send(JSON.stringify(${JSON.stringify(wsStart, null, 2)}));
};
ws.onmessage = (e) => {
  if (e.data instanceof ArrayBuffer) {
    // 纯二进制音频帧（零 Base64 开销）
  } else {
    const ev = JSON.parse(e.data);
${readyAction}
    if (ev.type === "alignment") {
      console.log("字幕对齐:", ev.text, ev.start_ms, ev.end_ms);
    }
    if (ev.type === "done") ws.close();
  }
};`;
  }

  return { python, ts, curl, ws };
}

export function generateASRCode(opts: ASRCodegenInput) {
  const base = (opts.baseUrl || "http://127.0.0.1:8080/v1").replace(/\/+$/, "");
  const auth = resolveAuthSnippets(opts.apiKey);
  const model = opts.model || "openai/gpt-transcribe";
  const modes = opts.modes && opts.modes.length > 0 ? opts.modes : ["file"];
  const supportsFile = modes.includes("file");
  const supportsRealtime = modes.includes("realtime");
  const extra = cleanExtra(opts.extra);

  const formFields: Record<string, string> = { model };
  if (opts.language) formFields.language = opts.language;
  if (opts.prompt) formFields.prompt = opts.prompt;
  if (opts.timestamps && opts.timestamps !== "none") formFields.timestamps = opts.timestamps;
  if (opts.diarize) formFields.diarize = "true";
  if (Object.keys(extra).length > 0) formFields.extra = JSON.stringify(extra);

  const python = supportsFile
    ? `${auth.pyImportOs}import httpx

data = ${toPythonLiteral(formFields, 0)}

with open("audio.wav", "rb") as f:
    resp = httpx.post(
        ${JSON.stringify(`${base}/audio/transcriptions`)},
        headers={"Authorization": ${auth.pyHeader}},
        data=data,
        files={"file": ("audio.wav", f, "audio/wav")},
        timeout=120.0,
    )
resp.raise_for_status()
print(resp.json())`
    : `# 当前模型 (${model}) 仅支持 realtime 实时流式识别，不支持整文件 HTTP 上传。\n# 请切换到「WS 实时识别」标签页查看调用代码。`;

  const curlParts = [
    `curl -sS ${base}/audio/transcriptions`,
    `  -H ${auth.curlHeader}`,
    `  -F 'model=${shellEscapeSingle(model)}'`,
    `  -F "file=@audio.wav"`,
  ];
  if (opts.language) curlParts.push(`  -F 'language=${shellEscapeSingle(opts.language)}'`);
  if (opts.prompt) curlParts.push(`  -F 'prompt=${shellEscapeSingle(opts.prompt)}'`);
  if (opts.timestamps && opts.timestamps !== "none") {
    curlParts.push(`  -F 'timestamps=${shellEscapeSingle(opts.timestamps)}'`);
  }
  if (opts.diarize) curlParts.push(`  -F 'diarize=true'`);
  if (Object.keys(extra).length > 0) {
    curlParts.push(`  -F 'extra=${shellEscapeSingle(JSON.stringify(extra))}'`);
  }
  const curl = supportsFile
    ? curlParts.join(" \\\n")
    : `# 当前模型 (${model}) 仅支持 realtime 实时流式识别，请使用 WebSocket 示例。`;

  const wsRate = opts.sampleRate || 16000;
  const wsChannels = opts.channels || 1;
  const wsStart: Record<string, unknown> = {
    type: "start",
    model,
    audio: { format: "pcm", sample_rate: wsRate, channels: wsChannels },
  };
  if (opts.language) wsStart.language = opts.language;
  if (Object.keys(extra).length > 0) wsStart.extra = extra;

  const ws = supportsRealtime
    ? `import fs from "node:fs";

const pcm = fs.readFileSync("audio.pcm"); // 16-bit LE PCM (${wsRate}Hz, ${wsChannels}ch)
const ws = new WebSocket("${base.replace(/^http/, "ws")}/audio/transcriptions/stream", [
  "dolphin.v2",
  ${auth.wsSubprotocol},
]);
ws.onopen = () => {
  ws.send(JSON.stringify(${JSON.stringify(wsStart, null, 2)}));
};
ws.onmessage = (e) => {
  const ev = JSON.parse(e.data);
  if (ev.type === "ready") {
    const chunkSize = ${Math.max(640, Math.round((wsRate * wsChannels * 2) / 10))}; // ~100ms
    for (let i = 0; i < pcm.length; i += chunkSize) {
      ws.send(pcm.subarray(i, i + chunkSize));
    }
    ws.send(JSON.stringify({ type: "finish" }));
  } else if (ev.type === "partial" || ev.type === "final") {
    console.log(ev.type, ev.text);
  } else if (ev.type === "done") {
    ws.close();
  }
};`
    : `// 当前模型 (${model}) 仅支持 file 整文件识别，不支持实时 WebSocket 流。`;

  return { python, curl, ws };
}

export interface VoiceCloneCodegenInput {
  baseUrl?: string;
  model: string;
  inputMode?: "file" | "url";
  filename?: string;
  audioUrl?: string;
  voiceId?: string;
  name?: string;
  promptText?: string;
  previewText?: string;
  language?: string;
  extra?: Record<string, unknown>;
}

export interface VoiceDesignCodegenInput {
  baseUrl?: string;
  model: string;
  prompt: string;
  previewText: string;
  voiceId?: string;
  name?: string;
  language?: string;
  extra?: Record<string, unknown>;
}

export function generateVoiceCloneCode(opts: VoiceCloneCodegenInput) {
  const base = (opts.baseUrl || "http://127.0.0.1:8080/v1").replace(/\/+$/, "");
  const model = opts.model || "minimax/speech-2.8-hd";
  const extra = cleanExtra(opts.extra);
  const endpoint = `${base}/audio/voices/clone`;

  if (opts.inputMode === "url") {
    const body: Record<string, unknown> = {
      model,
      audio_url: opts.audioUrl || "https://example.com/sample.wav",
    };
    if (opts.voiceId) body.voice_id = opts.voiceId;
    if (opts.name) body.name = opts.name;
    if (opts.promptText) body.prompt_text = opts.promptText;
    if (opts.previewText) body.preview_text = opts.previewText;
    if (opts.language) body.language = opts.language;
    if (Object.keys(extra).length > 0) body.extra = extra;

    const python = `import httpx

resp = httpx.post(
    ${JSON.stringify(endpoint)},
    headers={"Authorization": "Bearer sk-dolphin-YOUR_API_KEY"},
    json=${toPythonLiteral(body, 4)},
    timeout=120.0,
)
resp.raise_for_status()
voice = resp.json()
print("Cloned voice_id:", voice["voice_id"], "status:", voice["status"])`;

    const ts = `const resp = await fetch(${JSON.stringify(endpoint)}, {
  method: "POST",
  headers: {
    "Authorization": "Bearer sk-dolphin-YOUR_API_KEY",
    "Content-Type": "application/json",
  },
  body: JSON.stringify(${JSON.stringify(body, null, 2)}),
});
if (!resp.ok) throw new Error(await resp.text());
const voice = await resp.json();
console.log("Cloned voice_id:", voice.voice_id, "status:", voice.status);`;

    const curl = `curl -sS ${endpoint} \\
  -H "Authorization: Bearer sk-dolphin-YOUR_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '${shellEscapeSingle(JSON.stringify(body))}'`;

    return { python, ts, curl };
  }

  const filename = opts.filename || "sample.wav";
  const fields: Record<string, string> = { model };
  if (opts.voiceId) fields.voice_id = opts.voiceId;
  if (opts.name) fields.name = opts.name;
  if (opts.promptText) fields.prompt_text = opts.promptText;
  if (opts.previewText) fields.preview_text = opts.previewText;
  if (opts.language) fields.language = opts.language;
  if (Object.keys(extra).length > 0) fields.extra = JSON.stringify(extra);

  const python = `import httpx

data = ${toPythonLiteral(fields, 0)}

with open(${JSON.stringify(filename)}, "rb") as f:
    resp = httpx.post(
        ${JSON.stringify(endpoint)},
        headers={"Authorization": "Bearer sk-dolphin-YOUR_API_KEY"},
        data=data,
        files={"file": (${JSON.stringify(filename)}, f)},
        timeout=120.0,
    )
resp.raise_for_status()
voice = resp.json()
print("Cloned voice_id:", voice["voice_id"], "status:", voice["status"])`;

  const tsLines = Object.entries(fields).map(
    ([k, v]) => `form.append(${JSON.stringify(k)}, ${JSON.stringify(v)});`,
  );
  const ts = `import fs from "node:fs";

const form = new FormData();
${tsLines.join("\n")}
form.append("file", new Blob([fs.readFileSync(${JSON.stringify(filename)})]), ${JSON.stringify(filename)});

const resp = await fetch(${JSON.stringify(endpoint)}, {
  method: "POST",
  headers: { "Authorization": "Bearer sk-dolphin-YOUR_API_KEY" },
  body: form,
});
if (!resp.ok) throw new Error(await resp.text());
const voice = await resp.json();
console.log("Cloned voice_id:", voice.voice_id, "status:", voice.status);`;

  const curlParts = [
    `curl -sS ${endpoint}`,
    `  -H "Authorization: Bearer sk-dolphin-YOUR_API_KEY"`,
    ...Object.entries(fields).map(([k, v]) => `  -F '${k}=${shellEscapeSingle(v)}'`),
    `  -F "file=@${filename}"`,
  ];
  const curl = curlParts.join(" \\\n");

  return { python, ts, curl };
}

export function generateVoiceDesignCode(opts: VoiceDesignCodegenInput) {
  const base = (opts.baseUrl || "http://127.0.0.1:8080/v1").replace(/\/+$/, "");
  const model = opts.model || "minimax/speech-2.8-hd";
  const extra = cleanExtra(opts.extra);
  const endpoint = `${base}/audio/voices/design`;

  const body: Record<string, unknown> = {
    model,
    prompt: opts.prompt || "温暖克制的年轻女声，语速平稳自然。",
    preview_text: opts.previewText || "你好，欢迎体验全新设计的专属音色。",
  };
  if (opts.voiceId) body.voice_id = opts.voiceId;
  if (opts.name) body.name = opts.name;
  if (opts.language) body.language = opts.language;
  if (Object.keys(extra).length > 0) body.extra = extra;

  const python = `import base64
import httpx

resp = httpx.post(
    ${JSON.stringify(endpoint)},
    headers={"Authorization": "Bearer sk-dolphin-YOUR_API_KEY"},
    json=${toPythonLiteral(body, 4)},
    timeout=120.0,
)
resp.raise_for_status()
voice = resp.json()
print("Designed voice_id:", voice["voice_id"])
if voice.get("preview_audio"):
    ext = voice.get("preview_format") or "mp3"
    with open(f"preview.{ext}", "wb") as f:
        f.write(base64.b64decode(voice["preview_audio"]))

# 后续拿返回的 voice_id 走常规合成接口即可复用，不再消耗音色设计额度
tts = httpx.post(
    ${JSON.stringify(`${base}/audio/speech`)},
    headers={"Authorization": "Bearer sk-dolphin-YOUR_API_KEY"},
    json={"model": ${JSON.stringify(model)}, "voice": voice["voice_id"], "input": "用新设计的音色朗读正文。"},
)`;

  const ts = `const resp = await fetch(${JSON.stringify(endpoint)}, {
  method: "POST",
  headers: {
    "Authorization": "Bearer sk-dolphin-YOUR_API_KEY",
    "Content-Type": "application/json",
  },
  body: JSON.stringify(${JSON.stringify(body, null, 2)}),
});
if (!resp.ok) throw new Error(await resp.text());
const voice = await resp.json();
console.log("Designed voice_id:", voice.voice_id);
// 后续传入 voice.voice_id 调用 ${base}/audio/speech 即可复用`;

  const curl = `curl -sS ${endpoint} \\
  -H "Authorization: Bearer sk-dolphin-YOUR_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '${shellEscapeSingle(JSON.stringify(body))}'`;

  return { python, ts, curl };
}
