import http from "node:http";
import fs from "node:fs";

export interface PluginManifest {
  id: string;
  name: string;
  description?: string;
  optional_auth?: boolean;
  config_schema: Array<{
    key: string;
    label: string;
    type: "string" | "number" | "boolean" | "select";
    secret?: boolean;
    required?: boolean;
    placeholder?: string;
    default?: unknown;
    options?: Array<{ value: string; label: string }>;
  }>;
  capabilities?: {
    dynamic_models?: boolean;
    dynamic_voices?: boolean;
    streaming_tts?: boolean;
    duplex_tts?: boolean;
    realtime_asr?: boolean;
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
}

function readAll(req: http.IncomingMessage): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    req.on("data", (c) => chunks.push(Buffer.isBuffer(c) ? c : Buffer.from(c)));
    req.on("end", () => resolve(Buffer.concat(chunks)));
    req.on("error", reject);
  });
}

function sendJSON(res: http.ServerResponse, status: number, data: unknown) {
  const buf = Buffer.from(JSON.stringify(data), "utf8");
  res.writeHead(status, { "Content-Type": "application/json; charset=utf-8", "Content-Length": buf.length });
  res.end(buf);
}

/**
 * Start a Voice Gateway v3 plugin server (supports both local Unix socket and TCP HTTP).
 */
export function servePlugin(handlers: PluginHandlers, defaultPort = 9001) {
  const expectedToken = process.env.VG_PLUGIN_TOKEN || "";
  const socketPath = process.env.VG_PLUGIN_SOCKET || "";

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
        if (!handlers.voices) return sendJSON(res, 200, { voices: [] });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        return sendJSON(res, 200, { voices: await handlers.voices(body.config || {}, body.model_id || "") });
      }
      if (req.method === "POST" && req.url === "/tts") {
        if (!handlers.tts) return sendJSON(res, 501, { code: "UNSUPPORTED", message: "tts not implemented" });
        const body = JSON.parse((await readAll(req)).toString("utf8") || "{}");
        const out = await handlers.tts(body);
        res.writeHead(200, { "Content-Type": out.contentType, ...(out.headers || {}) });
        if (out.body instanceof Uint8Array) {
          res.end(out.body);
        } else {
          for await (const chunk of out.body) {
            res.write(chunk);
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
          body: raw,
        });
        const form = await request.formData();
        const file = form.get("file") as File | null;
        const payload = JSON.parse(String(form.get("payload") || "{}"));
        const buf = file ? Buffer.from(await file.arrayBuffer()) : Buffer.alloc(0);
        const result = await handlers.asr(buf, file?.name || "audio.wav", payload);
        return sendJSON(res, 200, result);
      }
      sendJSON(res, 404, { code: "NOT_FOUND", message: "not found" });
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      sendJSON(res, 500, { code: "PLUGIN_ERROR", message: msg });
    }
  });

  if (socketPath) {
    try {
      fs.unlinkSync(socketPath);
    } catch {}
    server.listen(socketPath);
  } else {
    const port = Number(process.env.VG_PLUGIN_PORT || defaultPort);
    server.listen(port, "127.0.0.1");
  }
  return server;
}
