import { useEffect, useState } from "react";
import { Window } from "@wailsio/runtime";
import { customWindowButtons } from "../lib/window";
import { MODAL_KEEP } from "../lib/modal";

/**
 * The Moraina mark: a squarified treemap of four tiles (build/appicon.svg),
 * redrawn on a 20 px grid so it stays crisp at toolbar size.
 */
export function AppMark({ className = "size-5" }: { className?: string }) {
  return (
    <svg viewBox="0 0 20 20" className={className} aria-hidden="true">
      <defs>
        <linearGradient id="dv-sky" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#38bdf8" />
          <stop offset="1" stopColor="#0284c7" />
        </linearGradient>
        <linearGradient id="dv-amber" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#fcd34d" />
          <stop offset="1" stopColor="#f59e0b" />
        </linearGradient>
        <linearGradient id="dv-emerald" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#34d399" />
          <stop offset="1" stopColor="#059669" />
        </linearGradient>
        <linearGradient id="dv-rose" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#fb7185" />
          <stop offset="1" stopColor="#e11d48" />
        </linearGradient>
      </defs>
      <path
        fill="url(#dv-sky)"
        d="M3 1H9.25A.75.75 0 0 1 10 1.75V18.25A.75.75 0 0 1 9.25 19H3A2 2 0 0 1 1 17V3A2 2 0 0 1 3 1Z"
      />
      <path
        fill="url(#dv-amber)"
        d="M11.75 1H17A2 2 0 0 1 19 3V9.25A.75.75 0 0 1 18.25 10H11.75A.75.75 0 0 1 11 9.25V1.75A.75.75 0 0 1 11.75 1Z"
      />
      <rect x="11" y="11" width="4" height="8" rx=".75" fill="url(#dv-emerald)" />
      <path
        fill="url(#dv-rose)"
        d="M16.75 11H18.25A.75.75 0 0 1 19 11.75V17A2 2 0 0 1 17 19H16.75A.75.75 0 0 1 16 18.25V11.75A.75.75 0 0 1 16.75 11Z"
      />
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
