#!/usr/bin/env python3
"""Sync Volcengine Doubao TTS voice preview URLs into catalog/volcengine.yaml.

Uses Volcengine OpenAPI `ListSpeakers` (Service: speech_saas_prod, Version: 2025-05-20)
with IAM Access Key (AK/SK) HMAC-SHA256 signing.

Usage:
  export VOLC_ACCESS_KEY_ID="AKLT..."
  export VOLC_SECRET_ACCESS_KEY="..."
  python3 scripts/sync_volc_voice_previews.py --dry-run
  python3 scripts/sync_volc_voice_previews.py
"""

from __future__ import annotations

import argparse
import concurrent.futures
import datetime
import hashlib
import hmac
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
from typing import Any

OPENAPI_HOST = "open.volcengineapi.com"
OPENAPI_SERVICE = "speech_saas_prod"
OPENAPI_REGION = "cn-beijing"
OPENAPI_VERSION = "2025-05-20"
OPENAPI_ACTION = "ListSpeakers"

# Maps Dolphin catalog model IDs to candidate ListSpeakers ResourceIDs.
MODEL_RESOURCE_IDS: dict[str, list[str]] = {
    "seed-tts-2.0": ["seed-tts-2.0"],
    "seed-tts-1.0": ["seed-tts-1.0"],
    "doubao-seed-tts-3.0": ["doubao-seed-tts-3.0", "seed-tts-3.0"],
}

EXPIRING_QUERY_KEYS = {
    "x-tos-expires",
    "x-tos-signature",
    "x-tos-date",
    "x-amz-expires",
    "x-amz-signature",
    "expires",
    "signature",
    "sign",
    "token",
    "auth_key",
}


def sha256_hex(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def hmac_sha256(key: bytes, msg: str) -> bytes:
    return hmac.new(key, msg.encode("utf-8"), hashlib.sha256).digest()


def quote_rfc3986(value: str) -> str:
    return urllib.parse.quote(value, safe="-_.~")


def canonical_query(params: dict[str, str]) -> str:
    return "&".join(f"{quote_rfc3986(k)}={quote_rfc3986(params[k])}" for k in sorted(params))


def sign_volc_openapi(
    *,
    method: str,
    host: str,
    path: str,
    query: dict[str, str],
    body: bytes,
    ak: str,
    sk: str,
    session_token: str = "",
    region: str = OPENAPI_REGION,
    service: str = OPENAPI_SERVICE,
    now: datetime.datetime | None = None,
) -> dict[str, str]:
    """Compute Volcengine OpenAPI HMAC-SHA256 authorization headers."""
    if now is None:
        now = datetime.datetime.now(datetime.timezone.utc)
    x_date = now.strftime("%Y%m%dT%H%M%SZ")
    short_date = x_date[:8]
    content_type = "application/json; charset=UTF-8"
    x_content_sha256 = sha256_hex(body)

    headers_to_sign: dict[str, str] = {
        "content-type": content_type,
        "host": host,
        "x-content-sha256": x_content_sha256,
        "x-date": x_date,
    }
    if session_token:
        headers_to_sign["x-security-token"] = session_token

    signed_keys = sorted(headers_to_sign.keys())
    signed_headers = ";".join(signed_keys)
    canonical_headers = "".join(f"{k}:{headers_to_sign[k]}\n" for k in signed_keys)

    canonical_req = "\n".join(
        [
            method.upper(),
            path,
            canonical_query(query),
            canonical_headers,
            signed_headers,
            x_content_sha256,
        ]
    )
    credential_scope = f"{short_date}/{region}/{service}/request"
    string_to_sign = "\n".join(
        [
            "HMAC-SHA256",
            x_date,
            credential_scope,
            sha256_hex(canonical_req.encode("utf-8")),
        ]
    )

    k_date = hmac_sha256(sk.encode("utf-8"), short_date)
    k_region = hmac_sha256(k_date, region)
    k_service = hmac_sha256(k_region, service)
    k_signing = hmac_sha256(k_service, "request")
    signature = hmac_sha256(k_signing, string_to_sign).hex()

    out = {
        "Content-Type": content_type,
        "Host": host,
        "X-Date": x_date,
        "X-Content-Sha256": x_content_sha256,
        "Authorization": (
            f"HMAC-SHA256 Credential={ak}/{credential_scope}, "
            f"SignedHeaders={signed_headers}, Signature={signature}"
        ),
    }
    if session_token:
        out["X-Security-Token"] = session_token
    return out


def call_list_speakers(
    *,
    ak: str,
    sk: str,
    session_token: str,
    resource_id: str,
    page: int,
    limit: int,
    endpoint: str = f"https://{OPENAPI_HOST}",
    timeout: int = 20,
) -> dict[str, Any]:
    parsed = urllib.parse.urlparse(endpoint)
    host = parsed.netloc
    path = parsed.path or "/"
    query = {"Action": OPENAPI_ACTION, "Version": OPENAPI_VERSION}
    payload = {
        "ResourceIDs": [resource_id],
        "Page": page,
        "Limit": limit,
    }
    body = json.dumps(payload, separators=(",", ":")).encode("utf-8")
    headers = sign_volc_openapi(
        method="POST",
        host=host,
        path=path,
        query=query,
        body=body,
        ak=ak,
        sk=sk,
        session_token=session_token,
    )
    url = f"{endpoint.rstrip('/')}/?{canonical_query(query)}"
    req = urllib.request.Request(url, data=body, headers=headers, method="POST")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        err_body = e.read().decode("utf-8", "ignore")
        raise RuntimeError(f"ListSpeakers HTTP {e.code} for {resource_id}: {err_body[:400]}") from e


def fetch_all_speakers(
    *,
    ak: str,
    sk: str,
    session_token: str,
    resource_id: str,
    endpoint: str,
    limit: int = 100,
) -> list[dict[str, Any]]:
    all_speakers: list[dict[str, Any]] = []
    page = 1
    while True:
        resp = call_list_speakers(
            ak=ak,
            sk=sk,
            session_token=session_token,
            resource_id=resource_id,
            page=page,
            limit=limit,
            endpoint=endpoint,
        )
        meta_err = (resp.get("ResponseMetadata") or {}).get("Error")
        if meta_err:
            raise RuntimeError(f"ListSpeakers API error for {resource_id}: {meta_err}")
        result = resp.get("Result") or {}
        speakers = result.get("Speakers") or []
        total = int(result.get("Total") or 0)
        all_speakers.extend(speakers)
        if not speakers or (total > 0 and len(all_speakers) >= total) or len(speakers) < limit:
            break
        page += 1
    return all_speakers


def normalize_url(url: str) -> str:
    p = urllib.parse.urlsplit(url.strip())
    encoded_path = urllib.parse.quote(p.path, safe="/:@!$&'()*+,;=-._~%")
    return urllib.parse.urlunsplit((p.scheme, p.netloc, encoded_path, p.query, p.fragment))


def pick_preview_url(speaker: dict[str, Any]) -> str:
    for key in ("TrialURL", "ShortTrialURL"):
        u = str(speaker.get(key) or "").strip()
        if not u.startswith("https://"):
            continue
        parsed = urllib.parse.urlparse(u)
        # Skip placeholder homepage links like https://www.volcengine.com/
        if parsed.netloc in ("www.volcengine.com", "volcengine.com") and parsed.path in ("", "/"):
            continue
        return normalize_url(u)
    return ""


def load_speakers_from_json(path: str) -> list[dict[str, Any]]:
    with open(path, "r", encoding="utf-8") as f:
        data = json.load(f)
    if isinstance(data, list):
        return data
    res = data.get("Result") if isinstance(data, dict) else None
    if isinstance(res, dict):
        return res.get("Speakers") or res.get("speakers") or []
    if isinstance(data, dict):
        return data.get("Speakers") or data.get("speakers") or []
    return []


def is_expiring_signed_url(url: str) -> bool:
    parsed = urllib.parse.urlparse(url)
    qs = urllib.parse.parse_qs(parsed.query, keep_blank_values=True)
    return any(k.lower() in EXPIRING_QUERY_KEYS for k in qs)


def verify_url_http200(url: str, timeout: int = 10) -> tuple[bool, str]:
    for method in ("HEAD", "GET"):
        req = urllib.request.Request(
            url,
            method=method,
            headers={"User-Agent": "Mozilla/5.0", "Range": "bytes=0-15"} if method == "GET" else {"User-Agent": "Mozilla/5.0"},
        )
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                ct = (resp.headers.get("Content-Type") or "").lower()
                if resp.status in (200, 206):
                    if ct.startswith("text/html"):
                        return False, f"unexpected content-type {ct}"
                    return True, f"HTTP {resp.status} ({ct or 'unknown'})"
                if method == "HEAD" and resp.status in (403, 405):
                    continue
                return False, f"HTTP {resp.status}"
        except urllib.error.HTTPError as e:
            if method == "HEAD" and e.code in (403, 405):
                continue
            return False, f"HTTP {e.code}"
        except Exception as e:
            return False, str(e)
    return False, "unreachable"


def catalog_voice_ids_needing_preview(catalog_path: str, overwrite: bool) -> dict[str, set[str]]:
    with open(catalog_path, "r", encoding="utf-8") as f:
        lines = f.readlines()
    needed: dict[str, set[str]] = {}
    in_voices = False
    cur_model: str | None = None
    i, n = 0, len(lines)
    while i < n:
        line = lines[i]
        if line.startswith("voices:"):
            in_voices = True
            i += 1
            continue
        if in_voices:
            mm = re.match(r"^  ([A-Za-z0-9._-]+):\s*$", line)
            if mm:
                cur_model = mm.group(1)
                needed.setdefault(cur_model, set())
                i += 1
                continue
        if cur_model:
            mv = re.match(r'^    - id:\s*"([^"]+)"\s*$', line)
            if mv:
                vid = mv.group(1)
                j = i + 1
                has_preview = False
                while j < n and lines[j].startswith("      "):
                    if lines[j].lstrip().startswith("preview_url:"):
                        has_preview = True
                    j += 1
                if overwrite or not has_preview:
                    needed[cur_model].add(vid)
                i = j
                continue
        i += 1
    return needed


def patch_catalog_yaml(
    catalog_path: str,
    previews_by_model: dict[str, dict[str, str]],
    *,
    overwrite: bool = False,
    dry_run: bool = False,
) -> dict[str, dict[str, int]]:
    with open(catalog_path, "r", encoding="utf-8") as f:
        lines = f.readlines()

    out: list[str] = []
    in_voices = False
    cur_model: str | None = None
    stats: dict[str, dict[str, int]] = {}

    i = 0
    n = len(lines)
    while i < n:
        line = lines[i]
        if line.startswith("voices:"):
            in_voices = True
            out.append(line)
            i += 1
            continue
        if in_voices:
            mm = re.match(r"^  ([A-Za-z0-9._-]+):\s*$", line)
            if mm:
                cur_model = mm.group(1)
                stats.setdefault(cur_model, {"total": 0, "kept": 0, "added": 0, "updated": 0, "still_missing": 0})
                out.append(line)
                i += 1
                continue
        if cur_model and cur_model in previews_by_model:
            mv = re.match(r'^    - id:\s*"([^"]+)"\s*$', line)
            if mv:
                vid = mv.group(1)
                st = stats[cur_model]
                st["total"] += 1
                block = [line]
                j = i + 1
                while j < n and lines[j].startswith("      "):
                    block.append(lines[j])
                    j += 1
                preview_idx = next((idx for idx, bl in enumerate(block) if bl.lstrip().startswith("preview_url:")), -1)
                new_url = previews_by_model[cur_model].get(vid, "")
                if preview_idx >= 0:
                    if overwrite and new_url:
                        block[preview_idx] = f'      preview_url: "{new_url}"\n'
                        st["updated"] += 1
                    else:
                        st["kept"] += 1
                elif new_url:
                    block.append(f'      preview_url: "{new_url}"\n')
                    st["added"] += 1
                else:
                    st["still_missing"] += 1
                out.extend(block)
                i = j
                continue
        out.append(line)
        i += 1

    if not dry_run:
        with open(catalog_path, "w", encoding="utf-8") as f:
            f.writelines(out)
    return stats


def resolve_credentials() -> tuple[str, str, str]:
    ak = (
        os.getenv("VOLC_ACCESS_KEY_ID")
        or os.getenv("VOLCENGINE_ACCESS_KEY_ID")
        or os.getenv("VOLC_AK")
        or ""
    ).strip()
    sk = (
        os.getenv("VOLC_SECRET_ACCESS_KEY")
        or os.getenv("VOLCENGINE_SECRET_ACCESS_KEY")
        or os.getenv("VOLC_SK")
        or ""
    ).strip()
    token = (os.getenv("VOLC_SESSION_TOKEN") or os.getenv("VOLCENGINE_SESSION_TOKEN") or "").strip()
    return ak, sk, token


def main() -> int:
    parser = argparse.ArgumentParser(description="Sync Volcengine Doubao TTS preview_url via ListSpeakers OpenAPI")
    parser.add_argument("--catalog", default="catalog/volcengine.yaml", help="Path to catalog/volcengine.yaml")
    parser.add_argument(
        "--models",
        default="seed-tts-2.0,seed-tts-1.0,doubao-seed-tts-3.0",
        help="Comma-separated model IDs to sync",
    )
    parser.add_argument(
        "--from-json",
        action="append",
        default=[],
        metavar="MODEL=PATH",
        help="Load ListSpeakers JSON exported from Volcengine API Explorer (repeatable, skips OpenAPI calls)",
    )
    parser.add_argument("--endpoint", default=f"https://{OPENAPI_HOST}", help="Volcengine OpenAPI base URL")
    parser.add_argument("--dry-run", action="store_true", help="Inspect & verify without modifying catalog YAML")
    parser.add_argument("--overwrite", action="store_true", help="Overwrite existing preview_url entries")
    parser.add_argument("--allow-signed", action="store_true", help="Allow URLs containing expiring signature query params")
    parser.add_argument("--skip-verify", action="store_true", help="Skip HTTP 200 verification of candidate URLs")
    parser.add_argument("--workers", type=int, default=12, help="Concurrent HTTP verification workers")
    args = parser.parse_args()

    json_sources: dict[str, str] = {}
    for spec in args.from_json:
        if "=" not in spec:
            print(f"Error: --from-json expects MODEL=PATH, got {spec!r}", file=sys.stderr)
            return 2
        m_id, j_path = spec.split("=", 1)
        json_sources[m_id.strip()] = j_path.strip()

    ak, sk, token = resolve_credentials()
    if not json_sources and (not ak or not sk):
        print(
            "Error: missing Volcengine IAM credentials.\n"
            "Set VOLC_ACCESS_KEY_ID and VOLC_SECRET_ACCESS_KEY, or pass --from-json MODEL=PATH.",
            file=sys.stderr,
        )
        return 2

    target_models = list(json_sources.keys()) if json_sources else [m.strip() for m in args.models.split(",") if m.strip()]
    candidates: dict[str, dict[str, str]] = {}
    signed_skipped: dict[str, list[str]] = {}

    for model_id in target_models:
        model_map: dict[str, str] = {}
        if model_id in json_sources:
            speakers = load_speakers_from_json(json_sources[model_id])
            print(f"[info] {model_id} (JSON={json_sources[model_id]}): loaded {len(speakers)} speakers")
            for sp in speakers:
                vid = str(sp.get("VoiceType") or sp.get("voice_type") or "").strip()
                url = pick_preview_url(sp)
                if not vid or not url:
                    continue
                if is_expiring_signed_url(url) and not args.allow_signed:
                    signed_skipped.setdefault(model_id, []).append(f"{vid} -> {url[:90]}...")
                    continue
                model_map.setdefault(vid, url)
        else:
            rids = MODEL_RESOURCE_IDS.get(model_id, [model_id])
            for rid in rids:
                try:
                    speakers = fetch_all_speakers(
                        ak=ak,
                        sk=sk,
                        session_token=token,
                        resource_id=rid,
                        endpoint=args.endpoint,
                    )
                except Exception as e:
                    print(f"[warn] {model_id} (ResourceID={rid}): {e}", file=sys.stderr)
                    continue
                print(f"[info] {model_id} (ResourceID={rid}): fetched {len(speakers)} speakers")
                for sp in speakers:
                    vid = str(sp.get("VoiceType") or "").strip()
                    url = pick_preview_url(sp)
                    if not vid or not url:
                        continue
                    if is_expiring_signed_url(url) and not args.allow_signed:
                        signed_skipped.setdefault(model_id, []).append(f"{vid} -> {url[:90]}...")
                        continue
                    model_map.setdefault(vid, url)
                if model_map:
                    break
        candidates[model_id] = model_map

    if signed_skipped:
        print("\n[warning] Skipped expiring signed URLs (pass --allow-signed ONLY if you understand they will expire):")
        for m, items in signed_skipped.items():
            print(f"  {m}: {len(items)} signed URLs skipped (sample: {items[0]})")

    needed_ids = catalog_voice_ids_needing_preview(args.catalog, args.overwrite)
    for m in list(candidates.keys()):
        want = needed_ids.get(m, set())
        candidates[m] = {vid: u for vid, u in candidates[m].items() if vid in want}

    verified: dict[str, dict[str, str]] = {m: {} for m in target_models}
    if args.skip_verify:
        verified = candidates
    else:
        unique_urls = sorted({u for mp in candidates.values() for u in mp.values()})
        print(f"\n[info] Verifying {len(unique_urls)} unique candidate preview URLs...")
        url_ok: dict[str, tuple[bool, str]] = {}
        with concurrent.futures.ThreadPoolExecutor(max_workers=max(1, args.workers)) as ex:
            for u, res in zip(unique_urls, ex.map(verify_url_http200, unique_urls)):
                url_ok[u] = res
        bad_count = 0
        for m, mp in candidates.items():
            for vid, u in mp.items():
                ok, detail = url_ok[u]
                if ok:
                    verified[m][vid] = u
                else:
                    bad_count += 1
                    if bad_count <= 10:
                        print(f"  [bad] {m}/{vid}: {detail} ({u})")
        print(f"[info] Verification finished: valid={sum(len(v) for v in verified.values())}, failed={bad_count}")

    stats = patch_catalog_yaml(
        args.catalog,
        verified,
        overwrite=args.overwrite,
        dry_run=args.dry_run,
    )
    mode_label = "DRY RUN" if args.dry_run else "UPDATED"
    print(f"\n=== Summary ({mode_label}) ===")
    for m in target_models:
        st = stats.get(m, {})
        print(
            f"  {m}: total={st.get('total', 0)}, kept={st.get('kept', 0)}, "
            f"added={st.get('added', 0)}, updated={st.get('updated', 0)}, still_missing={st.get('still_missing', 0)}"
        )
    if not args.dry_run:
        print("\nNext step: run `go test -race ./internal/driver/builtin ./internal/driver/volcengine` to verify strict YAML contracts.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
