// @vitest-environment jsdom
import { act, cleanup, render, screen } from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { BoardLanes } from "./BoardLanes";

afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

it("keeps a departing lane inert in order and reverses from its current height if it returns", () => {
  const animations: { from: string; to: string; progress: number; finish?: () => void; cancel: () => void }[] = [];
  const animate = function (this: HTMLElement, frames: { gridTemplateRows: string }[]) {
    const animation = {
      from: frames[0].gridTemplateRows, to: frames[1].gridTemplateRows,
      progress: 0, cancel: vi.fn(), finish: undefined as (() => void) | undefined,
    };
    animations.push(animation);
    return {
      cancel: animation.cancel,
      effect: { getComputedTiming: () => ({ progress: animation.progress }) },
      set onfinish(callback: () => void) { animation.finish = callback; },
    };
  };
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  Object.defineProperty(HTMLElement.prototype, "animate", { configurable: true, value: animate });
  try {
    const a = { id: "42", content: <button>First lane</button> };
    const b = { id: "43", content: <button>Second lane</button> };
    const tree = (lanes: typeof a[], moved?: (id: string) => boolean) =>
      <StrictMode><BoardLanes lanes={lanes} moved={moved} /></StrictMode>;
    const { rerender } = render(tree([a, b]));
    const first = screen.getByRole("button", { name: "First lane" });
    const slot = first.closest(".pr-lane-slot")!;
    rerender(tree([b]));
    expect(screen.queryByRole("button", { name: "First lane" })).toBeNull();
    expect(slot.hasAttribute("inert")).toBe(true);
    expect(slot.nextElementSibling?.textContent).toBe("Second lane");
    expect(animations[0]).toMatchObject({ from: "1fr", to: "0fr" });

    animations[0].progress = 0.49;
    rerender(tree([a, b]));
    expect(animations[0].cancel).toHaveBeenCalled();
    expect(animations[1]).toMatchObject({ from: "0.51fr", to: "1fr" });
    act(() => animations[0].finish?.());
    expect(screen.getByRole("button", { name: "First lane" })).toBe(first);

    rerender(tree([b]));
    act(() => animations.at(-1)?.finish?.());
    expect(first.isConnected).toBe(false);

    rerender(tree([a, b]));
    expect(animations.at(-1)).toMatchObject({ from: "0fr", to: "1fr" });
    expect(animations.at(-1)?.cancel).not.toHaveBeenCalled();

    animations.at(-1)!.progress = 0.5;
    rerender(tree([b], id => id === "42"));
    const footprint = screen.getByText("First lane").closest(".pr-lane-slot")!;
    expect(footprint.hasAttribute("data-moved")).toBe(true);
    rerender(tree([b]));
    expect(footprint.hasAttribute("data-moved")).toBe(true);
    rerender(tree([a, b]));
    expect(footprint.hasAttribute("data-moved")).toBe(false);
  } finally {
    Reflect.deleteProperty(HTMLElement.prototype, "animate");
  }
});
