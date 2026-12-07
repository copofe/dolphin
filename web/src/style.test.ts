import { expect, it } from "vitest";
import css from "./style.css?raw";
import indexHtml from "../index.html?raw";

it.each([
  "check-line",
  "inline-label",
  "s-rotating",
  "s-expired",
  "s-healthy",
  "s-degraded",
  "s-unhealthy",
  "s-draining",
  "s-suspended",
  "vg-switch",
  "vg-dialog",
])(
  "declares a style for .%s",
  (name) => {
    const rule = new RegExp(`\\.${name}(?![\\w-])[^{}]*\\{`);
    expect(rule.test(css), `missing style rule for .${name}`).toBe(true);
  },
);

it("declares full light and dark theme engine tokens and Tailwind v4 @theme mapping", () => {
  expect(css).toContain('@import "tailwindcss";');
  expect(css).toContain("@theme inline");
  expect(css).toContain("color-scheme: light dark;");
  expect(css).toContain('meta[name="color-scheme"][content="dark"]');
  expect(css).toContain('meta[name="color-scheme"][content="light"]');
  expect(css).toContain("@media (prefers-color-scheme: dark)");
  expect(css).toContain(":root.dark");
  for (const token of [
    "--color-canvas",
    "--color-surface",
    "--color-border",
    "--color-fg",
    "--color-accent",
    "--color-danger-text",
  ]) {
    expect(css, `missing @theme token ${token}`).toContain(token);
  }
});

it("applies modern dialog scroll containment, entry keyframes, and forced-colors rules", () => {
  expect(css).toMatch(/dialog:modal\s*\{[^}]*overscroll-behavior:\s*contain/);
  expect(css).toMatch(/dialog::backdrop\s*\{[^}]*overflow:\s*hidden[^}]*overscroll-behavior:\s*contain/s);
  expect(css).toContain("@keyframes vg-dialog-in");
  expect(css).toContain("@keyframes vg-sheet-in");
  expect(css).toContain("@keyframes vg-backdrop-in");
  expect(css).not.toContain("transition-behavior: allow-discrete");
  expect(css).toContain("@media (forced-colors: active)");
  expect(css).not.toMatch(/color-mix\(\s*in\s+oklch/);
});

it("configures zero-FOUC color-scheme meta and synchronous bootstrap script in index.html", () => {
  expect(indexHtml).toContain('<meta name="color-scheme" content="light dark" />');
  expect(indexHtml).toContain('localStorage.getItem(key)');
  expect(indexHtml).toContain('document.documentElement');
});
