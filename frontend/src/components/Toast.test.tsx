// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Toast } from "./Toast";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const wait = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

describe("Toast", () => {
  it("goes by itself after a few seconds", () => {
    const onDone = vi.fn();
    render(<Toast message="Moved" onDone={onDone} />);
    wait(3900);
    expect(onDone).not.toHaveBeenCalled();
    wait(200);
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("stays longer with an action, and while the mouse or the focus is on it", () => {
    const onDone = vi.fn();
    render(<Toast message="Hidden" onDone={onDone} action={{ label: "Undo", onClick: vi.fn() }} />);
    wait(5000);
    expect(onDone).not.toHaveBeenCalled();
    const toast = screen.getByRole("status");
    fireEvent.mouseEnter(toast);
    wait(60_000);
    expect(onDone).not.toHaveBeenCalled();
    fireEvent.mouseLeave(toast);
    const undo = screen.getByRole("button", { name: /Undo/ });
    act(() => {
      undo.focus();
    });
    wait(60_000);
    expect(onDone).not.toHaveBeenCalled();
    act(() => {
      undo.blur();
    });
    wait(10_000);
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("runs its action on Ctrl+Z, so the keyboard reaches it in time", () => {
    const onDone = vi.fn();
    const onClick = vi.fn();
    render(<Toast message="Hidden" onDone={onDone} action={{ label: "Undo", onClick }} />);
    expect(screen.getByRole("button", { name: /Undo/ }).getAttribute("aria-keyshortcuts")).toBe("Control+Z");
    fireEvent.keyDown(window, { key: "z", ctrlKey: true });
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("leaves Ctrl+Z to a text field being typed in", () => {
    const onClick = vi.fn();
    render(
      <>
        <input aria-label="field" />
        <Toast message="Hidden" onDone={vi.fn()} action={{ label: "Undo", onClick }} />
      </>,
    );
    fireEvent.keyDown(screen.getByRole("textbox", { name: "field" }), { key: "z", ctrlKey: true });
    expect(onClick).not.toHaveBeenCalled();
  });
});
