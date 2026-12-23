// @vitest-environment happy-dom
import { useRef, useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MODAL_KEEP, useModal } from "./modal";

afterEach(cleanup);

function Dialog({
  onClose,
  canClose = true,
  focusSecond = false,
}: {
  onClose: () => void;
  canClose?: boolean;
  focusSecond?: boolean;
}) {
  const second = useRef<HTMLButtonElement>(null);
  const { ref, onKeyDown } = useModal({ onClose, canClose, initialFocus: focusSecond ? second : undefined });
  return (
    <div ref={ref} onKeyDown={onKeyDown} data-testid="overlay">
      <button>first</button>
      <button ref={second}>second</button>
      <button>last</button>
    </div>
  );
}

function App({ onClose = vi.fn(), canClose = true, focusSecond = false }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <div {...{ [MODAL_KEEP]: "" }}>
        <button>caption</button>
      </div>
      <main>
        <button
          onClick={() => {
            setOpen(true);
          }}
        >
          open
        </button>
      </main>
      {open && (
        <Dialog
          onClose={() => {
            onClose();
            setOpen(false);
          }}
          canClose={canClose}
          focusSecond={focusSecond}
        />
      )}
    </>
  );
}

const button = (name: string) => screen.getByRole("button", { name });

describe("useModal", () => {
  it("makes the app behind it inert, keeps the caption buttons, and undoes it on close", () => {
    render(<App />);
    const opener = button("open");
    opener.focus();
    fireEvent.click(opener);
    expect(screen.getByRole("main", { hidden: true }).inert).toBe(true);
    expect(button("caption").closest("[inert]")).toBeNull();
    expect(document.activeElement).toBe(button("first"));

    fireEvent.keyDown(button("first"), { key: "Escape" });
    expect(screen.queryByTestId("overlay")).toBeNull();
    expect(screen.getByRole("main").inert).toBe(false);
    expect(document.activeElement).toBe(opener); // focus goes back
  });

  it("focuses initialFocus first", () => {
    render(<App focusSecond />);
    fireEvent.click(button("open"));
    expect(document.activeElement).toBe(button("second"));
  });

  it("keeps Tab inside the dialog", () => {
    render(<App />);
    fireEvent.click(button("open"));
    button("last").focus();
    fireEvent.keyDown(button("last"), { key: "Tab" });
    expect(document.activeElement).toBe(button("first"));
    fireEvent.keyDown(button("first"), { key: "Tab", shiftKey: true });
    expect(document.activeElement).toBe(button("last"));
  });

  it("ignores Escape while it cannot close (busy)", () => {
    const onClose = vi.fn();
    render(<App onClose={onClose} canClose={false} />);
    fireEvent.click(button("open"));
    fireEvent.keyDown(button("first"), { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByTestId("overlay")).toBeTruthy();
  });

  it("keeps window-wide shortcuts from the app behind it", () => {
    const onWindowKey = vi.fn();
    window.addEventListener("keydown", onWindowKey);
    try {
      render(<App />);
      fireEvent.click(button("open"));
      fireEvent.keyDown(button("first"), { key: "t", ctrlKey: true });
      expect(onWindowKey).not.toHaveBeenCalled();
    } finally {
      window.removeEventListener("keydown", onWindowKey);
    }
  });
});
