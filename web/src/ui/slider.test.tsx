// @vitest-environment happy-dom
import { createSignal } from "solid-js";
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { DialSlider } from "./slider";

function mockRect(el: Element, rect: Partial<DOMRect>) {
  const full = {
    x: rect.left ?? 0,
    y: rect.top ?? 0,
    left: rect.left ?? 0,
    top: rect.top ?? 0,
    right: (rect.left ?? 0) + (rect.width ?? 0),
    bottom: (rect.top ?? 0) + (rect.height ?? 0),
    width: rect.width ?? 0,
    height: rect.height ?? 0,
    toJSON() {
      return this;
    },
  } as DOMRect;
  vi.spyOn(el, "getBoundingClientRect").mockReturnValue(full);
}

describe("DialSlider", () => {
  let cleanup: (() => void) | undefined;
  let host: HTMLDivElement | undefined;

  afterEach(() => {
    cleanup?.();
    host?.remove();
    cleanup = undefined;
    host = undefined;
    vi.restoreAllMocks();
  });

  function mount(initial = 1.0) {
    host = document.createElement("div");
    document.body.appendChild(host);
    const [val, setVal] = createSignal(initial);
    cleanup = render(
      () => (
        <DialSlider
          label="语速 Speed"
          min={0.5}
          max={2.0}
          step={0.05}
          unit="×"
          value={val()}
          onChange={setVal}
        />
      ),
      host,
    );
    const control = host.querySelector('[data-slot="slider-control"]') as HTMLElement;
    const track = host.querySelector('[data-slot="slider-track"]') as HTMLElement;
    const indicator = host.querySelector('[data-slot="slider-indicator"]') as HTMLElement;
    const thumb = host.querySelector('[data-slot="slider-thumb"]') as HTMLElement;
    return { val, setVal, host, control, track, indicator, thumb };
  }

  it("uses full-width track as layout container instead of conflicting absolute class", () => {
    const { track, indicator, thumb } = mount(1.25);
    expect(track).toBeTruthy();
    expect(track.className).not.toContain("absolute");
    expect(track.className).toContain("w-full");
    expect(track.className).toContain("h-full");
    expect(indicator.style.width).toBe("50%");
    expect(thumb.style.position).toBe("absolute");
  });

  it("updates value on pointer down and pointer drag across the track", async () => {
    const { val, control, track, host: container } = mount(1.0);
    await new Promise((r) => setTimeout(r, 10));
    mockRect(track, { left: 100, top: 0, width: 200, height: 36 });

    // Simulate pointerdown at 75% across the track (x = 250 -> 0.5 + 0.75 * 1.5 = 1.625 -> snaps to 1.65)
    control.dispatchEvent(
      new PointerEvent("pointerdown", {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        pointerId: 1,
        pointerType: "mouse",
        isPrimary: true,
        clientX: 250,
        clientY: 18,
      }),
    );

    await new Promise((r) => setTimeout(r, 10));
    expect(val()).toBeCloseTo(1.65, 2);

    // Drag to 25% (x = 150 -> 0.5 + 0.25 * 1.5 = 0.875 -> snaps to 0.90)
    document.dispatchEvent(
      new PointerEvent("pointermove", {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        pointerId: 1,
        pointerType: "mouse",
        isPrimary: true,
        clientX: 150,
        clientY: 18,
      }),
    );

    // Wait for requestAnimationFrame flush in @ui-sdk/core drag session
    await new Promise((r) => setTimeout(r, 40));

    expect(val()).toBeCloseTo(0.9, 2);
    expect(container.textContent).toContain("0.90×");

    document.dispatchEvent(
      new PointerEvent("pointerup", {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        pointerId: 1,
        pointerType: "mouse",
        isPrimary: true,
        clientX: 150,
        clientY: 18,
      }),
    );
  });

  it("does not jump slider value when clicking the numeric readout button to edit", async () => {
    const { val, track, host: container } = mount(1.0);
    await new Promise((r) => setTimeout(r, 10));
    mockRect(track, { left: 0, top: 0, width: 200, height: 36 });

    const btn = container.querySelector('button[title="点击直接输入数值"]') as HTMLButtonElement;
    expect(btn).toBeTruthy();

    btn.dispatchEvent(
      new PointerEvent("pointerdown", {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        pointerId: 2,
        pointerType: "mouse",
        isPrimary: true,
        clientX: 195,
        clientY: 18,
      }),
    );
    btn.click();
    await new Promise((r) => setTimeout(r, 10));

    // Value must stay at 1.0 (not jump to 2.0) and input must appear
    expect(val()).toBe(1.0);
    const input = container.querySelector('input[inputmode="decimal"]') as HTMLInputElement;
    expect(input).toBeTruthy();
    input.value = "1.75";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    await new Promise((r) => setTimeout(r, 10));
    expect(val()).toBe(1.75);
  });

  it("supports keyboard arrow adjustment via the native range input", async () => {
    const { val, host: container } = mount(1.0);
    await new Promise((r) => setTimeout(r, 10));

    const range = container.querySelector('[data-slot="slider-thumb-input"]') as HTMLInputElement;
    expect(range).toBeTruthy();
    range.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true }));
    await new Promise((r) => setTimeout(r, 10));
    expect(val()).toBeCloseTo(1.05, 2);
  });
});
