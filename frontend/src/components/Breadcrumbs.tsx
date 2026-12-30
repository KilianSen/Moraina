import { Fragment, useEffect, useLayoutEffect, useRef, useState } from "react";
import { ChevronRight, Folder } from "lucide-react";
import type { Crumb } from "../lib/api";
import { Name } from "./Name";
import { displayName } from "../lib/display";

/** Crumbs past this many collapse their middle into "…". */
const MAX_SHOWN = 4;

/**
 * How far the path is collapsed: 0 as above; 1 the first and the last crumb
 * beside the "…"; 2 only the "…" and the last crumb. It collapses one step
 * further while a crumb's name is cut short (in the title bar, beside many
 * tabs), and starts over when the space or the path changes.
 */
type Level = 0 | 1 | 2;

/** Which crumbs show at a level, and where the "…" goes among them (-1: nowhere). */
function layout(crumbs: Crumb[], level: Level): { shown: Crumb[]; hidden: Crumb[]; at: number } {
  const n = crumbs.length;
  if (level === 0 && n > MAX_SHOWN) {
    return { shown: [...crumbs.slice(0, 1), ...crumbs.slice(-2)], hidden: crumbs.slice(1, -2), at: 1 };
  }
  if (level === 1 && n > 2) {
    return { shown: [...crumbs.slice(0, 1), ...crumbs.slice(-1)], hidden: crumbs.slice(1, -1), at: 1 };
  }
  if (level === 2 && n > 1) {
    return { shown: crumbs.slice(-1), hidden: crumbs.slice(0, -1), at: 0 };
  }
  return { shown: crumbs, hidden: [], at: -1 };
}

/**
 * The path from the scanned folder to the focused one. The focused folder
 * always stays visible: in deep folders the middle collapses into "…" (a
 * menu of the folders in between), and the remaining ancestors shrink
 * before it does.
 *
 * `scope` says whether the view shown keeps to this folder: "folder" marks
 * it (a search in it), "scan" quiets the path (the view looks at the whole
 * scan); without it every view keeps to the folder anyway.
 */
export function Breadcrumbs({
  crumbs,
  onOpen,
  scope,
}: {
  crumbs: Crumb[];
  onOpen: (id: number) => void;
  scope?: "folder" | "scan";
}) {
  const navRef = useRef<HTMLElement>(null);
  const path = crumbs.map((c) => c.id).join("/");
  // The level for this path at this width; measured (a ResizeObserver fires
  // before the paint) as the space or the crumbs change size.
  const [fit, setFit] = useState({ path, width: -1, level: 0 as Level });
  const level = fit.path === path ? fit.level : 0;
  const latest = useRef({ path, crumbs });
  const check = useRef<(() => void) | null>(null);
  useEffect(() => {
    latest.current = { path, crumbs };
  });
  useEffect(() => {
    const nav = navRef.current;
    if (!nav || typeof ResizeObserver === "undefined") {
      return;
    }
    const fitNow = () => {
      const width = nav.clientWidth;
      // A name is cut short: its text is, or its crumb is narrower than the button.
      const cut = [...nav.querySelectorAll<HTMLElement>("[data-crumb]")].some((b) => {
        const crumb = b.parentElement;
        return b.scrollWidth > b.clientWidth + 1 || (!!crumb && crumb.scrollWidth > crumb.clientWidth + 1);
      });
      setFit((f) => {
        const now = latest.current;
        if (f.path !== now.path || f.width !== width) {
          return { path: now.path, width, level: 0 };
        }
        const next = (f.level + 1) as Level;
        const more = f.level < 2 && layout(now.crumbs, next).hidden.length > layout(now.crumbs, f.level).hidden.length;
        return cut && more ? { ...f, level: next } : f;
      });
    };
    const ro = new ResizeObserver(fitNow);
    ro.observe(nav);
    check.current = fitNow;
    return () => {
      ro.disconnect();
      check.current = null;
    };
  }, []);
  // After each change, before the paint: collapse further if a name is still cut short.
  useLayoutEffect(() => {
    check.current?.();
  });
  const { shown, hidden, at } = layout(crumbs, level);

  return (
    <nav
      ref={navRef}
      aria-label="Folder path"
      aria-description={
        scope === "scan"
          ? "The view shown looks at the whole scan"
          : scope === "folder"
            ? "The view shown keeps to this folder"
            : undefined
      }
      className="flex min-w-0 flex-1 items-center overflow-hidden"
    >
      {shown.map((c, i) => {
        const last = i === shown.length - 1;
        return (
          <Fragment key={c.id}>
            {i === at && (
              <span className="flex shrink-0 items-center">
                {i > 0 && <ChevronRight className="size-3.5 shrink-0 text-fg-subtle" />}
                <HiddenCrumbs crumbs={hidden} onOpen={onOpen} />
              </span>
            )}
            <span
              className={`flex min-w-0 items-center overflow-hidden ${
                last ? (shown.length > 1 ? "max-w-[75%] min-w-16 shrink" : "max-w-full shrink") : "shrink-[3]"
              }`}
            >
              {(i > 0 || i === at) && <ChevronRight className="size-3.5 shrink-0 text-fg-subtle" />}
              <button
                data-crumb
                className={`min-w-6 truncate rounded-md px-1.5 py-1 focus-ring hover:bg-hover ${
                  !last
                    ? "max-w-40 text-fg-muted hover:text-fg"
                    : scope === "folder"
                      ? "bg-select font-semibold text-accent-text"
                      : scope === "scan"
                        ? "font-medium text-fg-muted"
                        : "font-semibold text-fg"
                }`}
                aria-current={last ? "location" : undefined}
                onClick={() => {
                  onOpen(c.id);
                }}
                title={displayName(c.name)}
              >
                <Name text={c.name} />
              </button>
            </span>
          </Fragment>
        );
      })}
    </nav>
  );
}

/** The "…" of a deep path: a menu of the folders it stands for. */
function HiddenCrumbs({ crumbs, onOpen }: { crumbs: Crumb[]; onOpen: (id: number) => void }) {
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);
  const open = pos !== null;
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!open) {
      return;
    }
    const close = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) {
        setPos(null);
      }
    };
    const onResize = () => {
      setPos(null);
    };
    window.addEventListener("mousedown", close);
    window.addEventListener("resize", onResize);
    ref.current?.querySelector<HTMLElement>("[role='menuitem']")?.focus();
    return () => {
      window.removeEventListener("mousedown", close);
      window.removeEventListener("resize", onResize);
    };
  }, [open]);
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (!open) {
      return;
    }
    const items = [...(ref.current?.querySelectorAll<HTMLElement>("[role='menuitem']") ?? [])];
    const i = items.indexOf(document.activeElement as HTMLElement);
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      setPos(null);
      ref.current?.querySelector("button")?.focus();
    } else if (e.key === "Tab") {
      setPos(null);
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      items[(i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus();
    } else if (e.key === "Home") {
      e.preventDefault();
      items[0]?.focus();
    } else if (e.key === "End") {
      e.preventDefault();
      items[items.length - 1]?.focus();
    }
  };
  return (
    <span ref={ref} className="relative shrink-0" onKeyDown={onKeyDown}>
      <button
        className="rounded-md px-1.5 py-1 text-fg-muted focus-ring hover:bg-hover hover:text-fg"
        title={crumbs.map((h) => displayName(h.name)).join(" › ")}
        aria-label={`${crumbs.length} more folders`}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={(e) => {
          if (open) {
            setPos(null);
            return;
          }
          const r = e.currentTarget.getBoundingClientRect();
          const menuWidth = 288;
          const left = Math.max(8, Math.min(r.left, window.innerWidth - menuWidth - 8));
          setPos({ top: r.bottom + 4, left });
        }}
      >
        …
      </button>
      {pos && (
        <span
          role="menu"
          style={pos}
          className="fixed z-30 flex max-h-80 w-72 flex-col overflow-y-auto rounded-xl border border-line/80 bg-raised/88 p-1 shadow-xl backdrop-blur-xl"
        >
          {crumbs.map((c, i) => (
            <button
              key={c.id}
              role="menuitem"
              className="flex h-8 items-center gap-2 rounded-lg pr-2.5 text-left outline-none hover:bg-hover focus-visible:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)]"
              style={{ paddingLeft: 10 + Math.min(i, 6) * 10 }}
              onClick={() => {
                setPos(null);
                onOpen(c.id);
              }}
            >
              <Folder className="size-4 shrink-0 fill-folder/25 text-folder" strokeWidth={1.75} />
              <span className="min-w-0 truncate">
                <Name text={c.name} />
              </span>
            </button>
          ))}
        </span>
      )}
    </span>
  );
}
