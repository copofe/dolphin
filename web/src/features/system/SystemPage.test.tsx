// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api, type AuditEntry } from "../../lib/api";
import { queryClient } from "../../lib/query";
import SystemPage from "./SystemPage";

let dispose: (() => void) | undefined;
let host: HTMLDivElement | undefined;

const sampleLogs: AuditEntry[] = [
  {
    id: 1042,
    actor: "admin",
    action: "route.pin",
    resource_type: "route",
    resource_id: "asr/prod",
    detail: { route_id: "asr/prod", pinned_target: "volcengine/bigmodel-asr" },
    created_at: "2026-12-23T03:48:12Z",
  },
  {
    id: 1041,
    actor: "admin",
    action: "apikey.create",
    resource_type: "api_key",
    resource_id: "key_9f2a",
    detail: { name: "生产客服后端" },
    created_at: "2026-12-23T02:55:41Z",
  },
];

async function flush() {
  await Promise.resolve();
  await new Promise((r) => setTimeout(r, 15));
}

afterEach(() => {
  dispose?.();
  dispose = undefined;
  host?.remove();
  host = undefined;
  queryClient.clear();
  vi.restoreAllMocks();
});

describe("SystemPage Studio redesign", () => {
  it("keeps detail panel collapsed by default, expands inline on row click, and collapses on close", async () => {
    vi.spyOn(api, "auditLogs").mockResolvedValue({ data: sampleLogs });

    host = document.createElement("div");
    document.body.appendChild(host);
    dispose = render(() => <SystemPage />, host);
    await flush();

    expect(host.querySelector('aside[aria-label="日志详情"]')).toBeNull();
    expect(host.querySelectorAll("tbody tr").length).toBe(2);

    // Click first row -> expands inline detail showing real AuditEntry.detail JSON
    host.querySelectorAll<HTMLTableRowElement>("tbody tr")[0].click();
    await flush();

    const detailAside = host.querySelector('aside[aria-label="日志详情"]');
    expect(detailAside).not.toBeNull();
    expect(detailAside?.textContent).toContain("#1042");
    expect(detailAside?.textContent).toContain("volcengine/bigmodel-asr");

    // Collapse via close button
    const closeBtn = host.querySelector<HTMLButtonElement>('button[aria-label="收起日志详情"]')!;
    closeBtn.click();
    await flush();
    expect(host.querySelector('aside[aria-label="日志详情"]')).toBeNull();
  });

  it("filters logs client-side by resource category", async () => {
    vi.spyOn(api, "auditLogs").mockResolvedValue({ data: sampleLogs });

    host = document.createElement("div");
    document.body.appendChild(host);
    dispose = render(() => <SystemPage />, host);
    await flush();

    const keyFilter = Array.from(host.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("API 密钥"),
    )!;
    keyFilter.click();
    await flush();

    const rows = host.querySelectorAll("tbody tr");
    expect(rows.length).toBe(1);
    expect(rows[0].textContent).toContain("apikey.create");
  });
});
