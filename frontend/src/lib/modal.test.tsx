// @vitest-environment happy-dom
import { useRef, useState } from "react";
import { createPortal } from "react-dom";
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

  it("gives focus back to the menu's button when the menu item that opened it is gone", () => {
    function MenuApp() {
      const [menu, setMenu] = useState(false);
      const [dialog, setDialog] = useState(false);
      return (
        <main>
          <div>
            <button
              aria-haspopup="menu"
              aria-expanded={menu}
              onClick={() => {
                setMenu(!menu);
              }}
            >
              Scans
            </button>
            {menu && (
              <div role="menu">
                <button
                  role="menuitem"
                  onClick={() => {
                    setMenu(false);
                    setDialog(true);
                  }}
                >
                  Export…
                </button>
              </div>
            )}
          </div>
          {dialog && (
            <Dialog
              onClose={() => {
                setDialog(false);
              }}
            />
          )}
        </main>
      );
    }
    render(<MenuApp />);
    fireEvent.click(button("Scans"));
    // The menu focuses its first item (a click alone does not focus a button in WebKit).
    const item = screen.getByRole("menuitem", { name: "Export…" });
    item.focus();
    fireEvent.click(item);
    expect(screen.queryByRole("menuitem")).toBeNull();
    expect(document.activeElement).toBe(button("first"));

    fireEvent.keyDown(button("first"), { key: "Escape" });
    expect(screen.queryByTestId("overlay")).toBeNull();
    expect(document.activeElement).toBe(button("Scans"));
  });

  it("copes with overlapping dialogs: the one closing last unlocks the app, focus stays with the one on top", () => {
    // A dialog still in its exit animation (as the command palette is) while
    // the next one opens: the first one's cleanup runs after the second's setup.
    function Named({ name }: { name: string }) {
      const { ref, onKeyDown } = useModal({ onClose: vi.fn() });
      return createPortal(
        <div ref={ref} onKeyDown={onKeyDown} data-testid={name}>
          <button>{name} button</button>
        </div>,
        document.body,
      );
    }
    function Two({ a, b }: { a: boolean; b: boolean }) {
      return (
        <>
          <main>
            <button>open</button>
          </main>
          {a && <Named name="a" />}
          {b && <Named name="b" />}
        </>
      );
    }
    const view = render(<Two a={false} b={false} />);
    const opener = button("open");
    opener.focus();
    view.rerender(<Two a b={false} />);
    expect(document.activeElement).toBe(button("a button"));
    view.rerender(<Two a b />);
    expect(document.activeElement).toBe(button("b button"));
    // The first one goes: the app stays locked, focus stays in the second one.
    view.rerender(<Two a={false} b />);
    expect(view.container.inert).toBe(true);
    expect(screen.getByRole("main", { hidden: true }).closest("[inert]")).not.toBeNull();
    expect(document.activeElement).toBe(button("b button"));
    // The second one goes: all usable again, focus back on the opener.
    view.rerender(<Two a={false} b={false} />);
    expect(view.container.inert).toBe(false);
    expect(screen.getByRole("main").closest("[inert]")).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it("closeThen runs the action once the dialog is gone, and leaves focus where the action put it", () => {
    function Host() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <main>
            <button>open</button>
            <input aria-label="search" />
          </main>
          {open && (
            <ActionDialog
              onClose={() => {
                setOpen(false);
              }}
            />
          )}
        </>
      );
    }
    function ActionDialog({ onClose }: { onClose: () => void }) {
      const { ref, onKeyDown, closeThen } = useModal({ onClose });
      return createPortal(
        <div ref={ref} onKeyDown={onKeyDown}>
          <button
            onClick={() => {
              closeThen(() => {
                // The app is usable again by now.
                expect(screen.getByRole("main").closest("[inert]")).toBeNull();
                screen.getByRole("textbox", { name: "search" }).focus();
              });
            }}
          >
            go
          </button>
        </div>,
        document.body,
      );
    }
    render(<Host />);
    fireEvent.click(button("go"));
    expect(screen.queryByRole("button", { name: "go" })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "search" }));
  });
});
