// @vitest-environment happy-dom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { NoteAnnouncer } from "./NoteAnnouncer";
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
    const toast = screen.getByRole("group", { name: "Note" });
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

  it("is read from a live region that was there before it, again for the same text", () => {
    const { rerender } = render(<NoteAnnouncer />);
    const region = screen.getByRole("status");
    expect(region.getAttribute("aria-live")).toBe("polite");
    expect(region.textContent).toBe("");
    rerender(
      <>
        <NoteAnnouncer />
        <Toast key={1} message="Moved" onDone={vi.fn()} />
      </>,
    );
    // The note itself is no live region: only the one mounted before it.
    expect(screen.getAllByRole("status")).toEqual([region]);
    wait(150);
    expect(region.textContent).toBe("Moved");
    // The same text again, as a new note: emptied, then read once more.
    rerender(
      <>
        <NoteAnnouncer />
        <Toast key={2} message="Moved" onDone={vi.fn()} />
      </>,
    );
    expect(region.textContent).toBe("");
    wait(150);
    expect(region.textContent).toBe("Moved");
  });
});
