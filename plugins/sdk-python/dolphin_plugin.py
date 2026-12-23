"""Zero-dependency Python 3 SDK for Dolphin external plugins (Voice Plugin Protocol v1)."""

from __future__ import annotations

import email.parser
import http.server
import json
import os
import signal
import socketserver
import sys
from typing import Any, Callable, Iterable


class PluginError(Exception):
    def __init__(self, status: int, code: str, message: str, retry_after: int = 0) -> None:
        super().__init__(message)
        self.status = status
        self.code = code
        self.message = message
        self.retry_after = retry_after


class ThreadingUnixHTTPServer(socketserver.ThreadingMixIn, socketserver.UnixStreamServer):
    daemon_threads = True
    allow_reuse_address = True


class VoicePlugin:
    """Declare manifest + handlers and serve over Unix Domain Socket or TCP."""

    def __init__(
        self,
        id: str,
        name: str,
        description: str = "",
        config_schema: list[dict[str, Any]] | None = None,
        static_models: list[dict[str, Any]] | None = None,
        capabilities: dict[str, bool] | None = None,
        optional_auth: bool = False,
    ) -> None:
        self.manifest: dict[str, Any] = {
            "id": id,
            "name": name,
            "description": description,
            "optional_auth": optional_auth,
            "config_schema": config_schema or [],
            "capabilities": capabilities or {},
            "static_models": static_models or [],
        }
        self._health_fn: Callable[[dict[str, Any]], None] | None = None
        self._models_fn: Callable[[dict[str, Any]], list[dict[str, Any]]] | None = None
        self._voices_fn: Callable[[dict[str, Any], str], list[dict[str, Any]]] | None = None
        self._tts_fn: Callable[[dict[str, Any]], tuple[bytes | Iterable[bytes], str, dict[str, str]]] | None = None
        self._asr_fn: Callable[[bytes, str, dict[str, Any]], dict[str, Any]] | None = None

    def health(self, fn: Callable[[dict[str, Any]], None]):
        self._health_fn = fn
        return fn

    def models(self, fn: Callable[[dict[str, Any]], list[dict[str, Any]]]):
        self._models_fn = fn
        self.manifest["capabilities"]["dynamic_models"] = True
        return fn

    def voices(self, fn: Callable[[dict[str, Any], str], list[dict[str, Any]]]):
        self._voices_fn = fn
        self.manifest["capabilities"]["dynamic_voices"] = True
        return fn

    def tts(self, fn: Callable[[dict[str, Any]], Any]):
        """Handler receives request dict and returns (bytes_or_iterable, content_type[, extra_headers])."""
        self._tts_fn = fn
        if "streaming_tts" not in self.manifest["capabilities"]:
            self.manifest["capabilities"]["streaming_tts"] = True
        return fn

    def asr(self, fn: Callable[[bytes, str, dict[str, Any]], dict[str, Any]]):
        """Handler receives (audio_bytes, filename, payload_dict) and returns transcript dict."""
        self._asr_fn = fn
        return fn

    def _make_handler(self, expected_token: str):
        plugin = self

        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, fmt: str, *args: Any) -> None:
                pass

            def _check_auth(self) -> bool:
                if not expected_token:
                    return True
                if self.headers.get("Authorization") != f"Bearer {expected_token}":
                    self._send_json(401, {"code": "UNAUTHORIZED", "message": "invalid plugin token"})
                    return False
                return True

            def _read_body(self) -> bytes:
                length = int(self.headers.get("Content-Length", "0") or "0")
                return self.rfile.read(length) if length > 0 else b""

            def _send_json(self, status: int, obj: Any, extra_headers: dict[str, str] | None = None) -> None:
                raw = json.dumps(obj, ensure_ascii=False).encode("utf-8")
                self.send_response(status)
                self.send_header("Content-Type", "application/json; charset=utf-8")
                self.send_header("Content-Length", str(len(raw)))
                if extra_headers:
                    for k, v in extra_headers.items():
                        self.send_header(k, v)
                self.end_headers()
                self.wfile.write(raw)

            def _handle_error(self, exc: Exception) -> None:
                if isinstance(exc, PluginError):
                    hdrs = {"Retry-After": str(exc.retry_after)} if exc.retry_after > 0 else None
                    self._send_json(exc.status, {"code": exc.code, "message": exc.message}, hdrs)
                else:
                    self._send_json(500, {"code": "PLUGIN_INTERNAL_ERROR", "message": str(exc)})

            def do_GET(self) -> None:
                if not self._check_auth():
                    return
                if self.path == "/manifest":
                    self._send_json(200, plugin.manifest)
                    return
                self._send_json(404, {"code": "NOT_FOUND", "message": "not found"})

            def do_POST(self) -> None:
                if not self._check_auth():
                    return
                try:
                    if self.path == "/health":
                        if plugin._health_fn is None:
                            self._send_json(404, {"code": "NOT_IMPLEMENTED", "message": "no custom health"})
                            return
                        data = json.loads(self._read_body() or b"{}")
                        plugin._health_fn(data.get("config") or {})
                        self._send_json(200, {"status": "ok"})
                        return

                    if self.path == "/models":
                        if plugin._models_fn is None:
                            self._send_json(200, {"models": plugin.manifest["static_models"]})
                            return
                        data = json.loads(self._read_body() or b"{}")
                        models = plugin._models_fn(data.get("config") or {})
                        self._send_json(200, {"models": models})
                        return

                    if self.path == "/voices":
                        if plugin._voices_fn is None:
                            self._send_json(404, {"code": "NOT_IMPLEMENTED", "message": "no dynamic voices"})
                            return
                        data = json.loads(self._read_body() or b"{}")
                        voices = plugin._voices_fn(data.get("config") or {}, data.get("model_id", ""))
                        self._send_json(200, {"voices": voices})
                        return

                    if self.path == "/tts":
                        if plugin._tts_fn is None:
                            self._send_json(501, {"code": "UNSUPPORTED", "message": "tts not implemented"})
                            return
                        data = json.loads(self._read_body() or b"{}")
                        res = plugin._tts_fn(data)
                        extra_hdrs: dict[str, str] = {}
                        if len(res) == 2:
                            audio, content_type = res
                        else:
                            audio, content_type, extra_hdrs = res
                        if isinstance(audio, (bytes, bytearray)):
                            buf = bytes(audio)
                            self.send_response(200)
                            self.send_header("Content-Type", content_type)
                            self.send_header("Content-Length", str(len(buf)))
                            for k, v in extra_hdrs.items():
                                self.send_header(k, v)
                            self.end_headers()
                            self.wfile.write(buf)
                        else:
                            # Chunked streaming audio transfer!
                            self.send_response(200)
                            self.send_header("Content-Type", content_type)
                            self.send_header("Transfer-Encoding", "chunked")
                            for k, v in extra_hdrs.items():
                                self.send_header(k, v)
                            self.end_headers()
                            for chunk in audio:
                                if not chunk:
                                    continue
                                self.wfile.write(f"{len(chunk):x}\r\n".encode("ascii"))
                                self.wfile.write(chunk)
                                self.wfile.write(b"\r\n")
                                self.wfile.flush()
                            self.wfile.write(b"0\r\n\r\n")
                            self.wfile.flush()
                        return

                    if self.path == "/asr":
                        if plugin._asr_fn is None:
                            self._send_json(501, {"code": "UNSUPPORTED", "message": "asr not implemented"})
                            return
                        ct = self.headers.get("Content-Type", "")
                        raw = self._read_body()
                        audio_bytes, filename, payload = _parse_multipart(ct, raw)
                        transcript = plugin._asr_fn(audio_bytes, filename, payload)
                        self._send_json(200, transcript)
                        return

                    self._send_json(404, {"code": "NOT_FOUND", "message": "unknown path"})
                except Exception as exc:
                    self._handle_error(exc)

        return Handler

    def run(self, host: str = "127.0.0.1", port: int = 9001) -> None:
        token = os.environ.get("DOLPHIN_PLUGIN_TOKEN", "")
        sock_path = os.environ.get("DOLPHIN_PLUGIN_SOCKET", "")
        handler_cls = self._make_handler(token)

        if sock_path:
            if os.path.exists(sock_path):
                os.unlink(sock_path)
            srv: Any = ThreadingUnixHTTPServer(sock_path, handler_cls)
        else:
            addr = os.environ.get("DOLPHIN_PLUGIN_ADDR", f"{host}:{port}")
            h, p = addr.rsplit(":", 1)
            srv = http.server.ThreadingHTTPServer((h, int(p)), handler_cls)

        def _stop(*_: Any) -> None:
            sys.exit(0)

        signal.signal(signal.SIGINT, _stop)
        signal.signal(signal.SIGTERM, _stop)
        try:
            srv.serve_forever()
        finally:
            srv.server_close()
            if sock_path and os.path.exists(sock_path):
                try:
                    os.unlink(sock_path)
                except OSError:
                    pass


def _parse_multipart(content_type: str, body: bytes) -> tuple[bytes, str, dict[str, Any]]:
    header = f"Content-Type: {content_type}\r\nMIME-Version: 1.0\r\n\r\n".encode("utf-8")
    msg = email.parser.BytesParser().parsebytes(header + body)
    audio = b""
    filename = "audio.wav"
    payload: dict[str, Any] = {}
    if msg.is_multipart():
        for part in msg.get_payload():
            name = part.get_param("name", header="content-disposition")
            if name == "file":
                audio = part.get_payload(decode=True) or b""
                fn = part.get_filename()
                if fn:
                    filename = fn
            elif name == "payload":
                raw = part.get_payload(decode=True) or b"{}"
                payload = json.loads(raw.decode("utf-8"))
    return audio, filename, payload
