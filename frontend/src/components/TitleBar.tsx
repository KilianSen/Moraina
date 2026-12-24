import { useEffect, useState } from "react";
import { Window } from "@wailsio/runtime";
import { customWindowButtons } from "../lib/window";
import { MODAL_KEEP } from "../lib/modal";

/**
 * The Moraina mark: a treemap slab with one tile risen into a block
 * (build/appicon.svg), drawn on a 20 px grid so it stays crisp at toolbar
 * size (build/windows/icon-sizes/appicon-20.svg). The first path, the whole
 * silhouette, keeps scaled edges between the colours from showing through.
 */
export function AppMark({ className = "size-5" }: { className?: string }) {
  return (
    <svg viewBox="0 0 20 20" className={className} aria-hidden="true">
      <path
        fill="#1f2733"
        d="M9 0h2v1h-2zM7 1h6v1h-6zM5 2h10v1h-10zM4 3h12v1h-12zM4 4h12v1h-12zM4 5h12v1h-12zM4 6h12v1h-12zM4 7h12v1h-12zM4 8h12v1h-12zM4 9h12v1h-12zM3 10h14v1h-14zM1 11h18v1h-18zM0 12h20v1h-20zM0 13h20v1h-20zM1 14h18v1h-18zM3 15h14v1h-14zM5 16h10v1h-10zM7 17h6v1h-6zM9 18h2v1h-2z"
      />
      <path fill="#bbf3f7" d="M9 0h2v1h-2zM7 1h6v1h-6zM5 2h10v1h-10zM5 3h10v1h-10zM7 4h6v1h-6zM9 5h2v1h-2z" />
      <path
        fill="#3ad2e0"
        d="M4 3h1v1h-1zM4 4h3v1h-3zM4 5h5v1h-5zM4 6h6v1h-6zM4 7h6v1h-6zM4 8h6v1h-6zM4 9h6v1h-6zM5 10h5v1h-5zM7 11h3v1h-3zM9 12h1v1h-1z"
      />
      <path
        fill="#0c879f"
        d="M15 3h1v1h-1zM13 4h3v1h-3zM11 5h5v1h-5zM10 6h6v1h-6zM10 7h6v1h-6zM10 8h6v1h-6zM10 9h6v1h-6zM10 10h5v1h-5zM10 11h3v1h-3zM10 12h1v1h-1z"
      />
      <path fill="#8f99a2" d="M3 10h1v1h-1zM16 10h1v1h-1zM1 11h2v1h-2zM17 11h2v1h-2z" />
      <path
        fill="#8d9bab"
        d="M4 10h1v1h-1zM3 11h4v1h-4zM1 12h8v1h-8zM3 13h7v1h-7zM5 14h7v1h-7zM7 15h6v1h-6zM9 16h2v1h-2z"
      />
      <path fill="#bcc6cf" d="M15 10h1v1h-1zM13 11h4v1h-4zM11 12h8v1h-8zM12 13h5v1h-5zM14 14h1v1h-1z" />
      <path
        fill="#6b7786"
        d="M0 12h1v1h-1zM0 13h3v1h-3zM1 14h4v1h-4zM3 15h4v1h-4zM5 16h4v1h-4zM7 17h3v1h-3zM9 18h1v1h-1z"
      />
      <path fill="#5f6873" d="M19 12h1v1h-1zM17 13h3v1h-3zM15 14h4v1h-4zM15 15h2v1h-2z" />
      <path fill="#1f2733" d="M10 13h2v1h-2zM12 14h2v1h-2z" />
      <path fill="#4b5664" d="M13 15h1v1h-1zM11 16h3v1h-3zM10 17h3v1h-3zM10 18h1v1h-1z" />
      <path fill="#161b24" d="M14 15h1v1h-1zM14 16h1v1h-1z" />
    </svg>
  );
}

/** Whether the window is maximised, kept current as it changes. */
function useMaximised(): boolean {
  const [maximised, setMaximised] = useState(false);
  useEffect(() => {
    let current = true;
    const check = () => {
      Window.IsMaximised()
        .then((m) => {
          if (current) {
            setMaximised(m);
          }
        })
        .catch(() => {
          // Not in a Wails window (vite preview): nothing to show.
        });
    };
    check();
    window.addEventListener("resize", check);
    return () => {
      current = false;
      window.removeEventListener("resize", check);
    };
  }, []);
  return maximised;
}

/** Whether the window is the active one; the buttons dim when it is not. */
function useWindowActive(): boolean {
  const [active, setActive] = useState(() => document.hasFocus());
  useEffect(() => {
    const on = () => {
      setActive(true);
    };
    const off = () => {
      setActive(false);
    };
    window.addEventListener("focus", on);
    window.addEventListener("blur", off);
    return () => {
      window.removeEventListener("focus", on);
      window.removeEventListener("blur", off);
    };
  }, []);
  return active;
}

// Segoe Fluent Icons (Windows 11) / Segoe MDL2 Assets (Windows 10) glyphs,
// the ones Windows draws its own caption buttons with.
const GLYPH = {
  minimise: "\uE921",
  maximise: "\uE922",
  restore: "\uE923",
  close: "\uE8BB",
} as const;

function CaptionButton({
  glyph,
  label,
  region,
  close,
  onClick,
}: {
  glyph: string;
  label: string;
  /** What Windows treats the button as: makes snap layouts show on maximise. */
  region: "minimize" | "maximize" | "close";
  close?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      tabIndex={-1}
      title={label}
      aria-label={label}
      onClick={onClick}
      style={{ "--wails-non-client-region": region } as React.CSSProperties}
      className={`no-drag flex h-full w-[46px] items-center justify-center font-[Segoe_Fluent_Icons,Segoe_MDL2_Assets] text-[10px] transition-colors duration-100 ${
        close
          ? "hover:bg-[#c42b1c] hover:text-white active:bg-[#c42b1c]/90 active:text-white/90"
          : "hover:bg-black/[0.06] active:bg-black/[0.04] dark:hover:bg-white/[0.08] dark:active:bg-white/[0.05]"
      }`}
    >
      {glyph}
    </button>
  );
}

/**
 * Minimise, maximise/restore and close, drawn by the app at the toolbar's
 * right end when the window has no native frame (Windows). Renders nothing
 * elsewhere.
 */
export function WindowButtons() {
  const maximised = useMaximised();
  const active = useWindowActive();
  if (!customWindowButtons) {
    return null;
  }
  return (
    // Usable while a dialog is open (lib/modal.ts): the window can still be
    // minimised, maximised and closed.
    <div {...{ [MODAL_KEEP]: "" }} className={`flex h-full shrink-0 self-stretch ${active ? "" : "text-fg-subtle"}`}>
      <CaptionButton
        glyph={GLYPH.minimise}
        label="Minimize"
        region="minimize"
        onClick={() => {
          void Window.Minimise();
        }}
      />
      <CaptionButton
        glyph={maximised ? GLYPH.restore : GLYPH.maximise}
        label={maximised ? "Restore" : "Maximize"}
        region="maximize"
        onClick={() => {
          void Window.ToggleMaximise();
        }}
      />
      <CaptionButton
        glyph={GLYPH.close}
        label="Close"
        region="close"
        close
        onClick={() => {
          void Window.Close();
        }}
      />
    </div>
  );
}
