#!/bin/sh
# End-to-end Chromium UI & API verification for Dolphin.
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

binary = os.environ.get("DOLPHIN_UI_TEST_BINARY", "bin/dolphin")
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
        if self.path == "/v1/audio/voices":
            body = json.dumps({"voices": ["af_heart", {"id": "zf_xiaobei", "name": "小北"}]}).encode()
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
        raw_body = self.rfile.read(length) if length > 0 else b""
        if self.path == "/v1/audio/speech":
            req = json.loads(raw_body.decode() or "{}")
            if not req.get("model") or not req.get("input") or req.get("response_format") != "wav":
                err = json.dumps({"error": f"invalid upstream speech payload: {req}"}).encode()
                self.send_response(400)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(err)))
                self.end_headers()
                self.wfile.write(err)
                return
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
    deadline = time.time() + timeout / 1000.0
    while time.time() < deadline:
        if evaluate(f"Boolean({js})"):
            return
        time.sleep(0.1)
    diag = evaluate(
        "JSON.stringify({url: location.href, w: innerWidth, dlg: !!document.querySelector('dialog[open],[role=dialog]'), text: document.body.innerText.slice(0, 400)})"
    )
    raise RuntimeError(f"wait_for timed out after {timeout}ms: {js}\nstate={diag}")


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


def check_mobile():
    browser("set", "viewport", "375", "812")
    wait_for("innerWidth === 375")
    assert evaluate("document.documentElement.scrollWidth <= innerWidth"), evaluate("""
        [...document.querySelectorAll('main *')].filter(el => el.getBoundingClientRect().right > innerWidth)
          .slice(0, 5).map(el => el.className)
    """)
    if evaluate("!!document.querySelector('#workspace')"):
        browser("click", '[aria-label="打开导航"]')
        wait_for("document.querySelector('[role=dialog] nav') !== null")
        assert evaluate("document.querySelectorAll('[role=dialog] nav a').length === 10")
        browser("press", "Escape")
        wait_for("!document.querySelector('[role=dialog] nav')")
    browser("set", "viewport", "1366", "900")
    wait_for("innerWidth === 1366")


def main():
    mock_srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), MockOpenAIHandler)
    mock_port = mock_srv.server_address[1]
    threading.Thread(target=mock_srv.serve_forever, daemon=True).start()

    biz_port = free_port()
    adm_port = free_port()
    workspace = tempfile.TemporaryDirectory(prefix="vg-v3-e2e-")
    tmpdir = Path(workspace.name)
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
        wait_for("document.body.innerText.includes('创建并登录')")
        check_mobile()
        browser("fill", "#vg-user", "admin")
        browser("fill", "#vg-pass", password)
        browser("fill", "#vg-confirm", password)
        browser("find", "role", "button", "click", "--name", "创建并登录")

        # 2) Land on /admin/providers -> empty state -> open /admin/plugins -> verify Echo Python & manual-save config drawer
        wait_for("location.pathname.endsWith('/providers') && document.body.innerText.includes('暂无供应商')")
        check_mobile()
        browser("click", "a[href='/admin/plugins']")
        wait_for("location.pathname.endsWith('/plugins') && document.body.innerText.includes('Echo Python') && document.body.innerText.includes('供应商驱动')")
        check_mobile()
        browser("click", '[aria-label="配置插件 echo-python"]')
        wait_for("document.querySelector('[role=dialog] [aria-label=\"启用插件 echo-python\"]') !== null")
        browser("click", '[role=dialog] [aria-label="启用插件 echo-python"]')
        browser("find", "role", "button", "click", "--name", "保存配置")
        wait_for("!document.querySelector('[role=dialog]') && document.body.innerText.includes('已停用')")
        browser("click", '[aria-label="配置插件 echo-python"]')
        wait_for("document.querySelector('[role=dialog] [aria-label=\"启用插件 echo-python\"]') !== null")
        browser("click", '[role=dialog] [aria-label="启用插件 echo-python"]')
        browser("find", "role", "button", "click", "--name", "保存配置")
        wait_for("!document.querySelector('[role=dialog]') && document.body.innerText.includes('运行中')")
        browser("click", "a[href='/admin/providers']")
        wait_for("location.pathname.endsWith('/providers')")
        print("[e2e] admin setup complete, empty state shown & /admin/plugins manual-save drawer verified")

        # 3) Click 添加供应商 -> pick OpenAI 兼容协议 -> configure Base URL & skip verify
        browser("find", "role", "button", "click", "--name", "添加供应商")
        wait_for("document.querySelector('dialog[open]')?.innerText.includes('OpenAI 兼容协议')")
        evaluate("""(() => {
          const btn = [...document.querySelectorAll('dialog[open] button')].find(b => b.innerText.includes('OpenAI 兼容协议'));
          btn.click();
          return true;
        })()""")
        wait_for("document.querySelector('dialog[open] input[aria-label=\"供应商 ID\"]') !== null")
        browser("fill", 'dialog[open] input[aria-label="供应商 ID"]', "local-kokoro")
        browser("fill", 'dialog[open] input[aria-label="显示名称"]', "本地 Kokoro")
        browser("fill", 'dialog[open] input[aria-label="服务 Base URL"]', f"http://127.0.0.1:{mock_port}/v1")
        browser("find", "role", "button", "click", "--name", "跳过验证")
        wait_for("document.querySelector('dialog[open]')?.innerText.includes('已接入就绪')")
        browser("find", "role", "button", "click", "--name", "前往添加模型")
        wait_for("location.search.includes('local-kokoro') && document.body.innerText.includes('暂无模型')")

        # Manage accounts in fixed right inspector: add, edit (verify masked password), probe connection
        wait_for("document.body.innerText.includes('添加账号')")
        browser("find", "role", "button", "click", "--name", "添加账号")
        wait_for("document.querySelector('[role=dialog] input[aria-label=\"账号名称\"]') !== null")
        browser("fill", '[role=dialog] input[aria-label="账号名称"]', "Mock A")
        browser("fill", '[role=dialog] input[type=password]', "mock-test-key")
        browser("fill", '[role=dialog] input[aria-label="最大并发数"]', "3")
        browser("find", "role", "button", "click", "--name", "保存账号")
        wait_for("!document.querySelector('[role=dialog]') && document.body.innerText.includes('Mock A')")
        check_mobile()
        browser("find", "role", "button", "click", "--name", "编辑")
        wait_for("""document.querySelector('[role=dialog] input[aria-label="最大并发数"]')?.value === '3'""")
        assert evaluate("""document.querySelector('[role=dialog] input[type=password]').value === ''""")
        browser("fill", '[role=dialog] input[aria-label="账号名称"]', "Mock B")
        browser("find", "role", "button", "click", "--name", "保存账号")
        wait_for("!document.querySelector('[role=dialog]') && document.body.innerText.includes('Mock B')")
        browser("find", "role", "button", "click", "--name", "测试连接")
        wait_for("document.body.innerText.includes('连接测试通过')")
        print("[e2e] instance, account, limits, credential masking and account probe passed")

        # 4) Models pane (always visible in main stage): probe upstream /v1/models, add Kokoro preset, expand inline voices
        wait_for("document.body.innerText.includes('探测上游模型')")
        browser("find", "role", "button", "click", "--name", "探测上游模型")
        wait_for("document.querySelector('dialog[open]')?.innerText.includes('kokoro')")
        browser("press", "Escape")
        wait_for("!document.querySelector('dialog[open]')")

        browser("find", "role", "button", "click", "--name", "手动添加模型")
        wait_for("document.body.innerText.includes('Kokoro-FastAPI 预设')")
        browser("find", "role", "button", "click", "--name", "Kokoro-FastAPI 预设")
        browser("find", "role", "button", "click", "--name", "添加并启用")
        wait_for("!document.querySelector('[role=dialog]') && document.body.innerText.includes('local-kokoro/kokoro')")
        # Click 音色 to expand the inline 2:1 voices column
        browser("find", "role", "button", "click", "--name", "音色")
        wait_for("document.body.innerText.includes('af_heart')")

        preview_status = evaluate("""(async () => {
          const res = await fetch('/admin/api/providers/local-kokoro/voices/preview', {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ model_id: 'kokoro', voice_id: 'af_heart', text: 'E2E preview' }),
          });
          return res.status;
        })()""")
        assert preview_status == 404, f"expected /voices/preview to be removed (404), got {preview_status}"
        assert evaluate("document.querySelector('[role=switch][aria-label*=Kokoro]').getAttribute('aria-checked') === 'true'")
        check_mobile()

        # Back to added providers list -> verify search/clear & status filter
        browser("click", "aside a[href='/admin/providers']")
        wait_for("document.querySelector('[aria-label=已添加的供应商]') !== null")
        browser("fill", "input[type=search]", "no-matching-provider")
        wait_for("document.body.innerText.includes('无匹配供应商')")
        browser("click", '[aria-label="清空供应商搜索"]')
        wait_for("document.querySelector('[aria-label=已添加的供应商]').innerText.includes('本地 Kokoro')")
        assert evaluate("document.activeElement.matches('input[type=search]')")
        browser("click", '[aria-label="实例状态"] button:nth-child(2)')
        wait_for("document.querySelector('[aria-label=已添加的供应商]').innerText.includes('1 个启用') && document.querySelector('[aria-label=已添加的供应商]').innerText.includes('合成 1')")
        browser("click", '[aria-label="实例状态"] button:first-child')
        print("[e2e] Kokoro TTS configured via preset, inline voices & added providers list verified")

        # Create second isolated compat instance (no accounts, verify probed models default unchecked, then opt in)
        browser("find", "role", "button", "click", "--name", "添加供应商")
        wait_for("document.querySelector('dialog[open]')?.innerText.includes('OpenAI 兼容协议')")
        evaluate("""(() => {
          const btn = [...document.querySelectorAll('dialog[open] button')].find(b => b.innerText.includes('OpenAI 兼容协议'));
          btn.click();
          return true;
        })()""")
        wait_for("document.querySelector('dialog[open] input[aria-label=\"供应商 ID\"]') !== null")
        browser("fill", 'dialog[open] input[aria-label="供应商 ID"]', "local-two")
        browser("fill", 'dialog[open] input[aria-label="服务 Base URL"]', f"http://127.0.0.1:{mock_port}/v1")
        browser("find", "role", "button", "click", "--name", "验证并启用")
        wait_for("document.querySelector('dialog[open]')?.innerText.includes('探测到') && document.querySelector('dialog[open]')?.innerText.includes('kokoro') && document.querySelector('dialog[open]')?.innerText.includes('已选 0 个')")
        evaluate("""(() => {
          const boxes = [...document.querySelectorAll('dialog[open] input[type=checkbox], dialog[open] [role=checkbox]')];
          if (boxes.length < 2) throw new Error('expected at least 2 probed model checkboxes');
          boxes.forEach((b) => b.click());
          return true;
        })()""")
        wait_for("document.querySelector('dialog[open]')?.innerText.includes('已选 2 个')")
        browser("find", "role", "button", "click", "--name", "完成接入")
        wait_for("document.querySelector('dialog[open]')?.innerText.includes('已接入就绪') && document.querySelector('dialog[open]')?.innerText.includes('立即去测试台试听')")
        browser("find", "role", "button", "click", "--name", "管理模型与账号池")
        wait_for("location.search.includes('local-two') && document.body.innerText.includes('local-two/kokoro') && document.body.innerText.includes('local-two/whisper-1')")
        assert evaluate("""(async()=> (await (await fetch('/admin/api/providers/local-two')).json()).accounts.length === 0)()""")
        browser("click", "aside a[href='/admin/providers']")
        wait_for("document.querySelector('[aria-label=已添加的供应商]').innerText.includes('local-two')")

        # 5) Switch to Playground Studio (zero API key prerequisite) -> voice library, synthesize, customize & ASR!
        check_mobile()
        browser("click", "a[href='/admin/playground']")
        wait_for("location.pathname.endsWith('/playground') && document.querySelector('[aria-label=开始合成]') !== null")
        # Pick voice via standalone 音色库 page
        browser("click", "a[href='/admin/voices']")
        wait_for("location.pathname.endsWith('/voices') && document.body.innerText.includes('Heart（美式女声）')")
        evaluate("""(() => {
          const row = [...document.querySelectorAll('tbody tr')].find(tr => tr.innerText.includes('Heart（美式女声）'));
          if (!row) throw new Error('voice row Heart not found in voice library');
          const btn = [...row.querySelectorAll('button')].find(b => b.innerText.includes('使用'));
          if (!btn) throw new Error('use button not found in voice row');
          btn.click();
          return true;
        })()""")
        wait_for("location.pathname.endsWith('/playground') && document.body.innerText.includes('Heart（美式女声）')")
        browser("click", "[aria-label='开始合成']")
        wait_for("document.body.innerText.includes('回填参数') && document.body.innerText.includes('ms')")
        # Switch inspector to 代码 tab and verify placeholder API key codegen
        browser("find", "role", "tab", "click", "--name", "代码")
        wait_for("document.body.innerText.includes('import httpx') && document.body.innerText.includes('/audio/speech')")
        assert evaluate("document.body.innerText.includes('sk-dolphin-YOUR_API_KEY') && !document.body.innerText.includes('调用密钥注入')"), "expected placeholder example code without API key selector"
        # Verify standalone 新建音色 page
        browser("click", "a[href='/admin/voices/new']")
        wait_for("location.pathname.endsWith('/voices/new') && document.body.innerText.includes('音色复刻') && document.body.innerText.includes('音色设计')")
        print("[e2e] Studio TTS feed, standalone voice library, voice customize & example code verified")

        # 6) ASR, API Keys, Usage, Audit Logs, and Model Routes
        browser("click", "a[href='/admin/asr']")
        wait_for("location.pathname.endsWith('/asr') && document.body.innerText.includes('文件转写') && document.body.innerText.includes('导入音频')")
        browser("click", "a[href='/admin/playground']")
        wait_for("location.pathname.endsWith('/playground')")
        check_mobile()

        # API Keys (560px drawer + issued modal)
        browser("click", "a[href='/admin/keys']")
        wait_for("location.pathname.endsWith('/keys') && document.body.innerText.includes('新建密钥')")
        browser("find", "role", "button", "click", "--name", "新建密钥")
        wait_for("document.querySelector('[role=dialog]')?.innerText.includes('签发密钥')")
        evaluate("""(() => {
          const dlg = document.querySelector('[role=dialog]');
          const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
          const nameInp = dlg.querySelector('input[placeholder*="生产客服"]');
          setter.call(nameInp, 'e2e-app');
          nameInp.dispatchEvent(new Event('input', { bubbles: true }));
          const numInputs = [...dlg.querySelectorAll('input[type=number]')];
          setter.call(numInputs[0], '2');
          numInputs[0].dispatchEvent(new Event('input', { bubbles: true }));
          return true;
        })()""")
        browser("find", "role", "button", "click", "--name", "签发密钥")
        wait_for("document.querySelector('dialog[open]')?.innerText.includes('密钥已签发')")
        secret_key = evaluate("""(() => {
          const dlg = document.querySelector('dialog[open]');
          const codes = [...dlg.querySelectorAll('code, pre')].map(el => el.textContent.trim());
          return codes.find(t => t.startsWith('sk-dolphin-') && !t.includes(' ')) || '';
        })()""")
        assert secret_key.startswith("sk-dolphin-"), f"failed to extract generated api key: {secret_key!r}"
        browser("press", "Escape")
        wait_for("!document.querySelector('dialog[open]') && document.body.innerText.includes('e2e-app')")
        check_mobile()
        wait_for("document.body.innerText.includes('并发 2')")
        browser("click", '[aria-label="配置密钥 e2e-app"]')
        wait_for("document.querySelector('[role=dialog]')?.innerText.includes('保存配置')")
        evaluate("""(() => {
          const dlg = document.querySelector('[role=dialog]');
          const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
          const numInputs = [...dlg.querySelectorAll('input[type=number]')];
          setter.call(numInputs[0], '4');
          numInputs[0].dispatchEvent(new Event('input', { bubbles: true }));
          return true;
        })()""")
        browser("find", "role", "button", "click", "--name", "保存配置")
        wait_for("!document.querySelector('[role=dialog]') && document.body.innerText.includes('并发 4')")
        browser("click", '[aria-label="删除密钥 e2e-app"]')
        wait_for("document.querySelector('[role=alertdialog]') !== null")
        assert evaluate("document.activeElement.closest('[role=alertdialog]') !== null")
        browser("press", "Escape")
        wait_for("!document.querySelector('[role=alertdialog]')")

        # Dark theme toggle
        browser("click", '[aria-label^="主题：跟随系统"]')
        browser("click", '[aria-label^="主题：浅色"]')
        wait_for("document.documentElement.classList.contains('dark')")

        # Usage (2-column cockpit)
        browser("click", "nav a[href='/admin/usage']")
        wait_for("document.body.innerText.includes('总请求') && document.body.innerText.includes('实时并发')")
        check_mobile()
        browser("reload")
        wait_for("location.pathname.endsWith('/usage') && document.body.innerText.includes('总请求') && document.body.innerText.includes('0 / 3')")

        # Audit logs (default full-width + click-to-expand inline detail)
        browser("click", "nav a[href='/admin/system']")
        wait_for("document.querySelector('[aria-label=操作日志列表] tbody tr') !== null")
        browser("click", "[aria-label='操作日志列表'] tbody tr")
        wait_for("document.querySelector('aside[aria-label=日志详情]') !== null")

        # Model routes (560px drawer + pin/unpin)
        browser("click", "nav a[href='/admin/routes']")
        wait_for("location.pathname.endsWith('/routes') && document.body.innerText.includes('新建路由')")
        check_mobile()
        browser("find", "role", "button", "click", "--name", "新建路由")
        wait_for("document.querySelector('[role=dialog]') !== null")
        evaluate("""(() => {
            const dlg = document.querySelector('[role=dialog]');
            const typeSel = dlg.querySelectorAll('select')[0];
            typeSel.value = 'tts';
            typeSel.dispatchEvent(new Event('change', { bubbles: true }));
        })()""")
        wait_for("document.querySelector('[role=dialog] input[placeholder*=\"asr/prod\"]')?.value === 'tts/default'")
        evaluate("""(() => {
            const dlg = document.querySelector('[role=dialog]');
            const selects = Array.from(dlg.querySelectorAll('select'));
            const modelSel = selects.find((s) => Array.from(s.options).some((o) => o.value === 'local-kokoro::kokoro'));
            if (!modelSel) throw new Error('local-kokoro::kokoro option not found');
            modelSel.value = 'local-kokoro::kokoro';
            modelSel.dispatchEvent(new Event('change', { bubbles: true }));
        })()""")
        browser("find", "role", "button", "click", "--name", "保存路由")
        wait_for("!document.querySelector('[role=dialog]') && document.body.innerText.includes('tts/default')")
        # Pin target inside drawer & save, then one-click unlock on table row
        browser("find", "role", "button", "click", "--name", "配置")
        wait_for("document.querySelector('[role=dialog]') && getComputedStyle(document.querySelector('[role=dialog]')).transform === 'none' && document.querySelector('[role=dialog] button[title=\"锁定全部流量至此目标\"]') !== null")
        browser("click", '[role=dialog] button[title="锁定全部流量至此目标"]')
        wait_for("document.querySelector('[role=dialog] button[title=\"取消锁定此目标\"][aria-pressed=\"true\"]') !== null")
        browser("find", "role", "button", "click", "--name", "保存路由")
        wait_for("!document.querySelector('[role=dialog]') && document.body.innerText.includes('已锁定')")
        browser("find", "role", "button", "click", "--name", "解锁")
        wait_for("!document.body.innerText.includes('已锁定')")
        print("[e2e] key creation, cancel deletion, dark theme, usage, audit and model routes passed")

        # 7) Call external business endpoints with the newly created API key!
        req = urllib.request.Request(
            f"http://127.0.0.1:{biz_port}/v1/models",
            headers={"Authorization": f"Bearer {secret_key}"},
        )
        with urllib.request.urlopen(req, timeout=5) as resp:
            models_json = json.loads(resp.read().decode())
        ids = [m["id"] for m in models_json["data"]]
        assert "local-kokoro/kokoro" in ids, f"expected local-kokoro/kokoro in {ids}"

        speech_req = urllib.request.Request(
            f"http://127.0.0.1:{biz_port}/v1/audio/speech",
            data=json.dumps({
                "model": "local-kokoro/kokoro",
                "voice": "af_heart",
                "input": "Hello v3 E2E",
                "stream": False,
                "audio": {"format": "wav"},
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

        # Verify legacy top-level response_format is strictly rejected under Style A
        legacy_req = urllib.request.Request(
            f"http://127.0.0.1:{biz_port}/v1/audio/speech",
            data=json.dumps({
                "model": "local-kokoro/kokoro",
                "voice": "af_heart",
                "input": "Legacy field test",
                "response_format": "wav",
            }).encode(),
            headers={
                "Authorization": f"Bearer {secret_key}",
                "Content-Type": "application/json",
            },
            method="POST",
        )
        try:
            urllib.request.urlopen(legacy_req, timeout=5)
            raise AssertionError("expected legacy response_format to be rejected with HTTP 400")
        except urllib.error.HTTPError as e:
            assert e.code == 400, f"expected 400 for legacy response_format, got {e.code}"
        # Verify /v1/audio/voices/design is blocked by default API key scopes (403 FORBIDDEN)
        design_req = urllib.request.Request(
            f"http://127.0.0.1:{biz_port}/v1/audio/voices/design",
            data=json.dumps({
                "model": "local-kokoro/kokoro",
                "prompt": "warm voice",
                "preview_text": "hello",
            }).encode(),
            headers={
                "Authorization": f"Bearer {secret_key}",
                "Content-Type": "application/json",
            },
            method="POST",
        )
        try:
            urllib.request.urlopen(design_req, timeout=5)
            raise AssertionError("expected 403 FORBIDDEN for default key without voice:design scope")
        except urllib.error.HTTPError as e:
            assert e.code == 403, f"expected 403 for missing voice:design scope, got {e.code}"
        browser("cookies", "clear")
        browser("click", "a[href='/admin/providers']")
        wait_for("document.querySelector('#vg-pass') !== null")
        browser("fill", "#vg-user", "admin")
        browser("fill", "#vg-pass", password)
        browser("find", "role", "button", "click", "--name", "登录")
        wait_for("document.body.innerText.includes('本地 Kokoro')")
        browser("hover", 'aside button[aria-haspopup="menu"]')
        browser("find", "role", "menuitem", "click", "--name", "退出账户")
        wait_for("document.querySelector('#vg-pass') !== null")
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
        workspace.cleanup()


if __name__ == "__main__":
    main()
PY
