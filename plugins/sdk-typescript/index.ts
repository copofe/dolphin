import http from "node:http";
import fs from "node:fs";

export class PluginError extends Error {
  status: number;
  code: string;
  retryAfter: number;
  constructor(status: number, code: string, message: string, retryAfter = 0) {
    super(message);
    this.status = status;
    this.code = code;
    this.retryAfter = retryAfter;
  }
}

export interface ConfigField {
  key: string;
  label: string;
  type: "string" | "boolean" | "select" | "textarea";
  scope: "provider" | "account";
  secret?: boolean;
  required?: boolean;
  advanced?: boolean;
  placeholder?: string;
  hint?: string;
  default?: string;
  options?: Array<{ value: string; label: string }>;
}

export interface PluginManifest {
  protocol_version?: string;
  roles?: Array<"driver" | "middleware" | "hook">;
  id: string;
  name: string;
  description?: string;
  endpoint_mode?: "fixed" | "optional" | "required";
  homepage?: string;
  default_endpoint?: string;
  optional_auth?: boolean;
  options_schema?: ConfigField[];
  config_schema: ConfigField[];
  capabilities?: {
    dynamic_models?: boolean;
    dynamic_voices?: boolean;
    streaming_tts?: boolean;
    duplex_tts?: boolean;
    realtime_asr?: boolean;
    voice_clone?: boolean;
    voice_design?: boolean;
  };
  static_models?: Array<Record<string, unknown>>;
}

export interface TTSResult {
  body: Buffer | Uint8Array | AsyncIterable<Uint8Array>;
  contentType: string;
  headers?: Record<string, string>;
}

export interface PluginHandlers {
  manifest: PluginManifest;
  health?: (config: Record<string, unknown>) => Promise<void> | void;
  models?: (config: Record<string, unknown>) => Promise<Array<Record<string, unknown>>>;
  voices?: (config: Record<string, unknown>, modelId: string) => Promise<Array<Record<string, unknown>>>;
  tts?: (req: Record<string, unknown>) => Promise<TTSResult>;
  asr?: (file: Buffer, filename: string, payload: Record<string, unknown>) => Promise<Record<string, unknown>>;
  beforeRoute?: (input: Record<string, unknown>, pluginOptions?: Record<string, unknown>) => Promise<Record<string, unknown>>;
  afterASR?: (input: Record<string, unknown>, pluginOptions?: Record<string, unknown>) => Promise<Record<string, unknown>>;
  onEvent?: (event: string, data: unknown, pluginOptions?: Record<string, unknown>) => Promise<void> | void;
}

function readAll(req: http.IncomingMessage): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    req.on("data", (c) => chunks.push(Buffer.isBuffer(c) ? c : Buffer.from(c)));
    req.on("end", () => resolve(Buffer.concat(chunks)));
    req.on("error", reject);
  });
}

function sendJSON(res: http.ServerResponse, status: number, data: unknown, extraHeaders?: Record<string, string>) {
  if (res.headersSent) {
    res.destroy();
    return;
  }
  const buf = Buffer.from(JSON.stringify(data), "utf8");
  res.writeHead(status, {
    "Content-Type": "application/json; charset=utf-8",
    "Content-Length": buf.length,
    ...(extraHeaders || {}),
  });
  res.end(buf);
}

/**
 * Start a Dolphin plugin server (supports both local Unix socket and TCP HTTP).
 */
export function servePlugin(handlers: PluginHandlers, defaultPort = 9001) {
  const expectedToken = process.env.DOLPHIN_PLUGIN_TOKEN || "";
  const socketPath = process.env.DOLPHIN_PLUGIN_SOCKET || "";

  const server = http.createServer(async (req, res) => {
    try {
      if (expectedToken && req.headers.authorization !== `Bearer ${expectedToken}`) {
        return sendJSON(res, 401, { code: "UNAUTHORIZED", message: "invalid plugin token" });
      }
      if (req.method === "GET" && req.url === "/manifest") {
        return sendJSON(res, 200, handlers.manifest);
      }
      if (req.method === "POST" && req.url === "/health") {
        if (!handlers.health) return sendJSON(res, 404, { code: "NOT_IMPLEMENTED", message: "no health" });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        await handlers.health(body.config || {});
        return sendJSON(res, 200, { status: "ok" });
      }
      if (req.method === "POST" && req.url === "/models") {
        if (!handlers.models) return sendJSON(res, 200, { models: handlers.manifest.static_models || [] });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        return sendJSON(res, 200, { models: await handlers.models(body.config || {}) });
      }
      if (req.method === "POST" && req.url === "/voices") {
        if (!handlers.voices) return sendJSON(res, 404, { code: "NOT_IMPLEMENTED", message: "no dynamic voices" });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        return sendJSON(res, 200, { voices: await handlers.voices(body.config || {}, body.model_id || "") });
      }
      if (req.method === "POST" && req.url === "/tts") {
        if (!handlers.tts) return sendJSON(res, 501, { code: "UNSUPPORTED", message: "tts not implemented" });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        const out = await handlers.tts(body);
        if (out.body instanceof Uint8Array) {
          res.writeHead(200, { "Content-Type": out.contentType, ...(out.headers || {}) });
          res.end(out.body);
        } else {
          const iter = out.body[Symbol.asyncIterator]();
          const first = await iter.next();
          res.writeHead(200, { "Content-Type": out.contentType, ...(out.headers || {}) });
          if (!first.done && first.value) res.write(first.value);
          while (true) {
            const step = await iter.next();
            if (step.done) break;
            if (step.value) res.write(step.value);
          }
          res.end();
        }
        return;
      }
      if (req.method === "POST" && req.url === "/asr") {
        if (!handlers.asr) return sendJSON(res, 501, { code: "UNSUPPORTED", message: "asr not implemented" });
        const raw = await readAll(req);
        const request = new Request("http://plugin/asr", {
          method: "POST",
          headers: { "content-type": req.headers["content-type"] || "" },
          body: new Uint8Array(raw),
        });
        const form = await request.formData();
        const file = form.get("file") as File | null;
        const payload = JSON.parse(String(form.get("payload") || "{}"));
        const buf = file ? Buffer.from(await file.arrayBuffer()) : Buffer.alloc(0);
        const result = await handlers.asr(buf, file?.name || "audio.wav", payload);
        return sendJSON(res, 200, result);
      }
      if (req.method === "POST" && req.url === "/middleware/before-route") {
        if (!handlers.beforeRoute) return sendJSON(res, 404, { code: "NOT_IMPLEMENTED", message: "not implemented" });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        return sendJSON(res, 200, await handlers.beforeRoute(body.input || {}, body.plugin_options));
      }
      if (req.method === "POST" && req.url === "/middleware/after-asr") {
        if (!handlers.afterASR) return sendJSON(res, 404, { code: "NOT_IMPLEMENTED", message: "not implemented" });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        return sendJSON(res, 200, await handlers.afterASR(body.input || {}, body.plugin_options));
      }
      if (req.method === "POST" && req.url === "/hook/event") {
        if (!handlers.onEvent) return sendJSON(res, 404, { code: "NOT_IMPLEMENTED", message: "not implemented" });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        await handlers.onEvent(String(body.event || ""), body.data, body.plugin_options);
        return sendJSON(res, 200, { ok: true });
      }
      sendJSON(res, 404, { code: "NOT_FOUND", message: "not found" });
    } catch (err: unknown) {
      if (err instanceof PluginError) {
        const hdrs = err.retryAfter > 0 ? { "Retry-After": String(err.retryAfter) } : undefined;
        return sendJSON(res, err.status, { code: err.code, message: err.message }, hdrs);
      }
      const msg = err instanceof Error ? err.message : String(err);
      sendJSON(res, 500, { code: "PLUGIN_ERROR", message: msg });
    }
  });

  const cleanup = () => {
    server.close(() => {
      if (socketPath) {
        try {
          fs.unlinkSync(socketPath);
        } catch {}
      }
      process.exit(0);
    });
  };
  process.once("SIGINT", cleanup);
  process.once("SIGTERM", cleanup);

  if (socketPath) {
    try {
      fs.unlinkSync(socketPath);
    } catch {}
    server.listen(socketPath);
  } else {
    const addr = process.env.DOLPHIN_PLUGIN_ADDR;
    if (addr && addr.includes(":")) {
      const idx = addr.lastIndexOf(":");
      server.listen(Number(addr.slice(idx + 1)), addr.slice(0, idx) || "127.0.0.1");
    } else {
      const port = Number(process.env.DOLPHIN_PLUGIN_PORT || defaultPort);
      server.listen(port, "127.0.0.1");
    }
  }
  return server;
}
