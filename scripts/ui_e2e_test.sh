#!/bin/sh
# End-to-end Chromium UI & API verification for Voice Gateway v3.
set -eu
cd "$(dirname "$0")/.."
exec "${PYTHON:-python3}" - "$@" <<'PY'
import http.server
import json
import math
import os
import socket
import struct
import subprocess
import tempfile
import threading
import time
import urllib.request
from pathlib import Path

binary = os.environ.get("VG_UI_TEST_BINARY", "bin/voice-gateway")
session = f"vg-v3-e2e-{os.getpid()}"
password = "v3-e2e-admin-password-2026"


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def make_wav_bytes(freq: float = 440.0, duration: float = 0.2, rate: int = 16000) -> bytes:
    n = int(rate * duration)
    pcm = bytearray()
    for i in range(n):
        pcm += struct.pack("<h", int(10000 * math.sin(2 * math.pi * freq * i / rate)))
    hdr = struct.pack(
        "<4sI4s4sIHHIIHH4sI",
        b"RIFF", 36 + len(pcm), b"WAVE", b"fmt ", 16, 1, 1, rate, rate * 2, 2, 16, b"data", len(pcm),
    )
    return hdr + bytes(pcm)


WAV_FIXTURE = make_wav_bytes()


class MockOpenAIHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

    def do_GET(self):
        if self.path == "/v1/models":
            body = json.dumps({"data": [{"id": "kokoro"}, {"id": "whisper-1"}]}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self.send_response(404)
        self.end_headers()

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0") or "0")
        _ = self.rfile.read(length) if length > 0 else b""
        if self.path == "/v1/audio/speech":
            self.send_response(200)
            self.send_header("Content-Type", "audio/wav")
            self.send_header("Content-Length", str(len(WAV_FIXTURE)))
            self.end_headers()
            self.wfile.write(WAV_FIXTURE)
            return
        if self.path == "/v1/audio/transcriptions":
            body = json.dumps({"text": "e2e mock transcript", "language": "zh"}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self.send_response(404)
        self.end_headers()


def browser(*args, source=None):
    res = subprocess.run(
        ["agent-browser", "--session", session, "--json", *args],
        input=source,
        text=True,
        capture_output=True,
        timeout=30,
    )
    if res.returncode:
        raise RuntimeError(f"agent-browser {' '.join(args)} failed:\n{res.stdout}\n{res.stderr}")
    return res


def evaluate(js: str):
    return json.loads(browser("eval", "--stdin", source=js).stdout)["data"]["result"]


def wait_for(js: str, timeout: int = 8000):
    browser("wait", "--fn", js, "--timeout", str(timeout))


def wait_http(url: str, timeout: float = 10.0):
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=1) as r:
                if r.status == 200:
                    return
        except Exception:
            time.sleep(0.1)
    raise RuntimeError(f"timed out waiting for {url}")


def main():
    mock_srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), MockOpenAIHandler)
    mock_port = mock_srv.server_address[1]
    threading.Thread(target=mock_srv.serve_forever, daemon=True).start()

    biz_port = free_port()
    adm_port = free_port()
    tmpdir = Path(tempfile.mkdtemp(prefix="vg-v3-e2e-"))
    plugins_dir = Path("plugins/examples").resolve()
    cfg_path = tmpdir / "gateway.yaml"
    cfg_path.write_text(f"""
server:
  env: development
  listen_business: "127.0.0.1:{biz_port}"
  listen_admin: "127.0.0.1:{adm_port}"
  enable_admin_ui: true
storage:
  dsn: "{tmpdir / 'gateway.db'}"
secret:
  key_file: "{tmpdir / 'master.key'}"
plugins:
  dir: "{plugins_dir}"
""".strip() + "\n")

    proc = subprocess.Popen(
        [binary, "-config", str(cfg_path)],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )

    try:
        wait_http(f"http://127.0.0.1:{adm_port}/readyz", timeout=15)
        print(f"[e2e] gateway ready: business=:{biz_port} admin=:{adm_port} mock=:{mock_port}")

        # 1) Open console -> Initial admin setup
        browser("open", f"http://127.0.0.1:{adm_port}/admin/")
        wait_for("document.body.innerText.includes('创建管理员并进入控制台')")
        browser("fill", "#vg-pass", password)
        browser("fill", "#vg-confirm", password)
        browser("find", "role", "button", "click", "--name", "创建管理员并进入控制台")

        # 2) Land on /admin/providers -> verify built-in vendors + Python subprocess plugin loaded
        wait_for("location.pathname.endsWith('/providers') && document.body.innerText.includes('Echo Python')")
        print("[e2e] admin setup complete & Echo Python plugin visible in sidebar")

        # 3) Select OpenAI Compat, paste mock Base URL + API Key, save & test connection
        browser("find", "text", "OpenAI 兼容 / 本地开源引擎", "click")
        wait_for("document.body.innerText.includes('服务 Base URL')")
        evaluate(f"""(() => {{
          const inputs = [...document.querySelectorAll('input')];
          const urlInput = inputs.find(i => i.placeholder.includes('8000/v1'));
          const keyInput = inputs.find(i => i.type === 'password');
          const setVal = (el, v) => {{
            const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
            setter.call(el, v);
            el.dispatchEvent(new Event('input', {{ bubbles: true }}));
          }};
          setVal(urlInput, 'http://127.0.0.1:{mock_port}/v1');
          setVal(keyInput, 'mock-test-key');
          return true;
        }})()""")
        browser("find", "role", "button", "click", "--name", "保存配置")
        wait_for("document.body.innerText.includes('已配置凭据')")
        browser("find", "role", "button", "click", "--name", "测试连接")
        wait_for("document.body.innerText.includes('连接测试通过')")
        print("[e2e] openai_compat credentials saved & connection test passed")

        # 4) Toggle Kokoro TTS switch ON -> voice panel expands -> test inline audition!
        evaluate("""(() => {
          const sw = document.querySelector('input[aria-label*="Kokoro TTS"]');
          sw.click();
          return true;
        })()""")
        wait_for("document.body.innerText.includes('af_heart') && document.body.innerText.includes('试听')")
        audition_status = evaluate("""(async () => {
          const res = await fetch('/admin/api/providers/openai_compat/voices/preview', {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ model_id: 'kokoro', voice_id: 'af_heart', text: 'E2E preview' }),
          });
          const buf = await res.arrayBuffer();
          return { status: res.status, bytes: buf.byteLength };
        })()""")
        assert audition_status["status"] == 200 and audition_status["bytes"] > 100, f"audition failed: {audition_status}"
        print(f"[e2e] Kokoro TTS enabled, voices displayed & inline audition returned {audition_status['bytes']} bytes")

        # 5) Switch to Playground (zero API key prerequisite) -> synthesize directly!
        browser("click", "a[href='/admin/playground']")
        wait_for("location.pathname.endsWith('/playground') && document.body.innerText.includes('立即合成试听')")
        browser("find", "role", "button", "click", "--name", "立即合成试听")
        wait_for("document.body.innerText.includes('合成结果') && document.body.innerText.includes('TTFA')")
        assert evaluate("document.body.innerText.includes('from openai import OpenAI')"), "missing live Python codegen"
        print("[e2e] zero-prerequisite Playground TTS synthesis & live codegen verified")

        # 6) Switch to Keys -> create API key -> test external /v1/models & /v1/audio/speech!
        browser("click", "a[href='/admin/keys']")
        wait_for("location.pathname.endsWith('/keys') && document.body.innerText.includes('新建 API Key')")
        browser("find", "role", "button", "click", "--name", "新建 API Key")
        wait_for("document.body.innerText.includes('立即签发密钥')")
        evaluate("""(() => {
          const dlg = document.querySelector('dialog[open]');
          const inp = dlg.querySelector('input');
          const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
          setter.call(inp, 'e2e-app');
          inp.dispatchEvent(new Event('input', { bubbles: true }));
          return true;
        })()""")
        browser("find", "role", "button", "click", "--name", "立即签发密钥")
        wait_for("document.body.innerText.includes('API Key 已生成')")
        secret_key = evaluate("""(() => {
          const dlg = document.querySelector('dialog[open]');
          const codes = [...dlg.querySelectorAll('code, pre')].map(el => el.textContent.trim());
          return codes.find(t => t.startsWith('vg_') && !t.includes(' ')) || '';
        })()""")
        assert secret_key.startswith("vg_"), f"failed to extract generated api key: {secret_key!r}"
        print(f"[e2e] created API key {secret_key[:12]}...")

        # 7) Call external business endpoints with the newly created API key!
        req = urllib.request.Request(
            f"http://127.0.0.1:{biz_port}/v1/models",
            headers={"Authorization": f"Bearer {secret_key}"},
        )
        with urllib.request.urlopen(req, timeout=5) as resp:
            models_json = json.loads(resp.read().decode())
        ids = [m["id"] for m in models_json["data"]]
        assert "openai_compat/kokoro" in ids, f"expected openai_compat/kokoro in {ids}"

        speech_req = urllib.request.Request(
            f"http://127.0.0.1:{biz_port}/v1/audio/speech",
            data=json.dumps({
                "model": "openai_compat/kokoro",
                "voice": "af_heart",
                "input": "Hello v3 E2E",
                "response_format": "wav",
            }).encode(),
            headers={
                "Authorization": f"Bearer {secret_key}",
                "Content-Type": "application/json",
            },
            method="POST",
        )
        with urllib.request.urlopen(speech_req, timeout=5) as resp:
            audio = resp.read()
        assert audio[:4] == b"RIFF" and len(audio) > 100, f"expected valid WAV audio, got {len(audio)} bytes"
        print(f"[e2e] external /v1/audio/speech returned valid {len(audio)}-byte WAV!")
        print("[e2e] ALL CHECKS PASSED!")
    finally:
        try:
            subprocess.run(["agent-browser", "--session", session, "close"], capture_output=True, timeout=10)
        except Exception:
            pass
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except Exception:
            proc.kill()
        mock_srv.shutdown()


if __name__ == "__main__":
    main()
PY
