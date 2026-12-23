import { readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const srcRoot = dirname(fileURLToPath(import.meta.url));

function walkFiles(dir: string, predicate: (rel: string) => boolean): string[] {
  const results: string[] = [];
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    const stat = statSync(full);
    if (stat.isDirectory()) {
      results.push(...walkFiles(full, predicate));
    } else {
      const rel = relative(srcRoot, full).replaceAll("\\", "/");
      if (predicate(rel)) results.push(rel);
    }
  }
  return results;
}

function extractImportSpecifiers(source: string): string[] {
  const specs: string[] = [];
  const re = /(?:import|export)\s+(?:type\s+)?(?:[\s\S]*?\s+from\s+)?["']([^"']+)["']/g;
  for (const match of source.matchAll(re)) {
    if (match[1]) specs.push(match[1]);
  }
  return specs;
}

function resolveRelativeImport(fromRel: string, spec: string): string | null {
  if (!spec.startsWith(".")) return null;
  const target = resolve(srcRoot, dirname(fromRel), spec);
  return relative(srcRoot, target).replaceAll("\\", "/");
}

const isNonTestSource = (rel: string) =>
  /\.(ts|tsx)$/.test(rel) && !/\.test\.(ts|tsx)$/.test(rel);

describe("frontend architectural boundaries", () => {
  it("keeps src/lib headless (no imports from ui, components, or features)", () => {
    const libFiles = walkFiles(join(srcRoot, "lib"), isNonTestSource);
    const violations: string[] = [];
    for (const rel of libFiles) {
      const content = readFileSync(join(srcRoot, rel), "utf8");
      for (const spec of extractImportSpecifiers(content)) {
        const resolved = resolveRelativeImport(rel, spec);
        if (!resolved) continue;
        if (
          resolved.startsWith("ui/") ||
          resolved === "ui" ||
          resolved.startsWith("components/") ||
          resolved.startsWith("features/")
        ) {
          violations.push(`${rel} -> ${spec} (${resolved})`);
        }
      }
    }
    expect(violations).toEqual([]);
  });

  it("keeps src/ui decoupled from features, components, and API transport", () => {
    const uiFiles = walkFiles(join(srcRoot, "ui"), isNonTestSource);
    const violations: string[] = [];
    for (const rel of uiFiles) {
      const content = readFileSync(join(srcRoot, rel), "utf8");
      for (const spec of extractImportSpecifiers(content)) {
        const resolved = resolveRelativeImport(rel, spec);
        if (!resolved) continue;
        if (
          resolved.startsWith("features/") ||
          resolved.startsWith("components/") ||
          resolved === "lib/api" ||
          resolved.startsWith("lib/api.")
        ) {
          violations.push(`${rel} -> ${spec} (${resolved})`);
        }
      }
    }
    expect(violations).toEqual([]);
  });

  it("forbids raw fetch() outside src/lib", () => {
    const files = [
      ...walkFiles(join(srcRoot, "features"), isNonTestSource),
      ...walkFiles(join(srcRoot, "components"), isNonTestSource),
      ...walkFiles(join(srcRoot, "ui"), isNonTestSource),
      "main.tsx",
    ];
    const violations: string[] = [];
    for (const rel of files) {
      const content = readFileSync(join(srcRoot, rel), "utf8");
      if (/\bfetch\s*\(/.test(content)) {
        violations.push(rel);
      }
    }
    expect(violations).toEqual([]);
  });

  it("requires centralized queryKeys instead of inline queryKey array literals", () => {
    const files = [
      ...walkFiles(join(srcRoot, "features"), isNonTestSource),
      ...walkFiles(join(srcRoot, "components"), isNonTestSource),
      "main.tsx",
    ];
    const inlineKeyRe =
      /queryKey:\s*(?:\(\)\s*=>\s*)?\[|(?:getQueryData|setQueryData)\s*(?:<[^>]*>)?\s*\(\s*\[/;
    const violations: string[] = [];
    for (const rel of files) {
      const content = readFileSync(join(srcRoot, rel), "utf8");
      if (inlineKeyRe.test(content)) {
        violations.push(rel);
      }
    }
    expect(violations).toEqual([]);
  });

  it("prevents reintroduction of legacy CSS tokens and deleted UI aliases", () => {
    const files = walkFiles(srcRoot, (rel) =>
      /\.(ts|tsx|css)$/.test(rel) && !/\.test\.(ts|tsx)$/.test(rel),
    );
    const bannedPatterns: Array<{ name: string; re: RegExp }> = [
      { name: "legacy --vg- CSS variable", re: /--vg-/ },
      { name: "deleted AlertBanner alias", re: /\bAlertBanner\b/ },
      { name: "deleted TooltipProvider no-op", re: /\bTooltipProvider\b/ },
      { name: "deleted AccordionItem alias", re: /\bAccordionItem\b/ },
      { name: "deleted ui/badge module", re: /["'][^"']*ui\/badge["']/ },
      { name: "deleted ui/feedback module", re: /["'][^"']*ui\/feedback["']/ },
    ];
    const violations: string[] = [];
    for (const rel of files) {
      const content = readFileSync(join(srcRoot, rel), "utf8");
      for (const { name, re } of bannedPatterns) {
        if (re.test(content)) {
          violations.push(`${rel}: ${name}`);
        }
      }
    }
    expect(violations).toEqual([]);
  });
});
