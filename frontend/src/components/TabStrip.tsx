import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  ChevronLeft,
  ChevronRight,
  FileClock,
  Folder,
  Globe,
  HardDrive,
  LoaderCircle,
  MemoryStick,
  Plus,
  X,
} from "lucide-react";
import { isMac } from "../lib/api";
import { formatBytes } from "../lib/format";
import { Name } from "./Name";
import { displayName } from "../lib/display";

/** A tab as the strip shows it. */
export interface TabItem {
  key: number;
  label: string;
  /** The tooltip: the full path, how big the scan is in memory. */
  title: string;
  kind: "drive" | "folder" | "saved" | "remote" | "new";
  /** Scanning, or opening: a spinning ring instead of the icon. */
  busy: boolean;
}

/** Above this much memory for all open scans the strip warns. */
export const MEMORY_WARNING = 3 * 1024 ** 3;

const mod = isMac ? "⌘" : "Ctrl+";

const ICONS = { drive: HardDrive, folder: Folder, saved: FileClock, remote: Globe, new: Plus };

/** The key that closes the focused tab: Delete, and on a Mac also ⌫ (most Mac keyboards have no forward delete). */
const isCloseKey = (key: string) => key === "Delete" || (isMac && key === "Backspace");

/** How wide the fade at a clipped edge of the strip is, in px. */
const FADE = 24;

/** The mask that fades the clipped edges of the strip: tabs go on past them. */
function fadeMask(left: boolean, right: boolean): string | undefined {
  if (!left && !right) {
    return undefined;
  }
  const from = left ? `transparent 0, #000 ${FADE}px` : "#000 0";
  const to = right ? `#000 calc(100% - ${FADE}px), transparent 100%` : "#000 100%";
  return `linear-gradient(to right, ${from}, ${to})`;
}

/**
 * Scrolls `list` horizontally just enough to show `el` whole (the active tab),
 * clear of the fades. Only the strip scrolls: scrollIntoView would also move
 * the window's own overflow-hidden ancestors.
 */
function revealInStrip(list: HTMLElement, el: HTMLElement) {
  // The strip is positioned, so it is the tab's offsetParent.
  const left = el.offsetLeft;
  const right = left + el.offsetWidth;
  const margin = list.scrollWidth > list.clientWidth ? FADE : 0;
  if (left - margin < list.scrollLeft) {
    list.scrollLeft = Math.max(0, left - margin);
  } else if (right + margin > list.scrollLeft + list.clientWidth) {
    list.scrollLeft = right + margin - list.clientWidth;
  }
}

/**
 * One tab per open scan, in the title bar (Toolbar in Chrome.tsx), as in a
 * browser: click to show, middle-click or × to close, + for a new tab. It is
 * always there, an empty tab included ("New tab"), so nothing moves when
 * the first scan starts. The empty space is part of the window's drag area.
 * Keyboard: arrows move between tabs, Delete (⌫ on a Mac) closes one; the
 * window-wide shortcuts are in App. More tabs than fit: the strip scrolls
 * with the mouse wheel or the arrows at its faded edges, and always shows
 * the active tab.
 */
export function TabStrip({
  tabs,
  activeKey,
  memory,
  onSelect,
  onClose,
  onNew,
}: {
  tabs: TabItem[];
  activeKey: number;
  /** The estimated memory of all open scans, in bytes. */
  memory: number;
  onSelect: (key: number) => void;
  onClose: (key: number) => void;
  onNew: () => void;
}) {
  const listRef = useRef<HTMLDivElement>(null);
  // Which edges clip tabs: they get a fade and a scroll button.
  const [clipped, setClipped] = useState({ left: false, right: false });
  const measure = useCallback(() => {
    const list = listRef.current;
    if (!list) {
      return;
    }
    const left = list.scrollLeft > 1;
    const right = list.scrollLeft + list.clientWidth < list.scrollWidth - 1;
    setClipped((c) => (c.left === left && c.right === right ? c : { left, right }));
  }, []);

  // With more tabs than fit, the strip scrolls to the tab shown: when it
  // changes, when tabs come or go, and when the window is resized.
  const reveal = useCallback(() => {
    const list = listRef.current;
    const el = document.getElementById(`scan-tab-${activeKey}`)?.parentElement;
    if (list && el) {
      revealInStrip(list, el);
    }
    measure();
  }, [activeKey, measure]);
  useLayoutEffect(reveal, [reveal, tabs.length]);
  // The strip as a whole resizes with the window: show the active tab again.
  // The tab list alone also resizes when a scroll button comes or goes: that
  // only changes which edges clip (revealing there would undo a wheel scroll).
  const stripRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const strip = stripRef.current;
    const list = listRef.current;
    if (!strip || !list || typeof ResizeObserver === "undefined") {
      return;
    }
    const outer = new ResizeObserver(reveal);
    const inner = new ResizeObserver(measure);
    outer.observe(strip);
    inner.observe(list);
    return () => {
      outer.disconnect();
      inner.disconnect();
    };
  }, [reveal, measure]);

  const scrollBy = (dir: -1 | 1) => {
    const list = listRef.current;
    if (list) {
      list.scrollBy({ left: dir * Math.max(96, list.clientWidth * 0.8), behavior: "smooth" });
    }
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    const i = tabs.findIndex((t) => t.key === activeKey);
    let next: TabItem | undefined;
    switch (e.key) {
      case "ArrowRight":
        next = tabs[(i + 1) % tabs.length];
        break;
      case "ArrowLeft":
        next = tabs[(i - 1 + tabs.length) % tabs.length];
        break;
      case "Home":
        next = tabs[0];
        break;
      case "End":
        next = tabs[tabs.length - 1];
        break;
      default:
        if (isCloseKey(e.key) && !e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
          e.preventDefault();
          onClose(activeKey);
        }
        return;
    }
    if (next) {
      e.preventDefault();
      onSelect(next.key);
      document.getElementById(`scan-tab-${next.key}`)?.focus();
    }
  };

  return (
    <div ref={stripRef} data-tab-strip className="flex min-w-0 flex-1 items-center gap-1 self-stretch">
      {clipped.left && <ScrollButton dir={-1} onClick={scrollBy} />}
      <div
        ref={listRef}
        role="tablist"
        aria-label="Open scans"
        className="relative flex min-w-0 [scrollbar-width:none] items-center gap-1 overflow-x-auto overflow-y-hidden py-1 [&::-webkit-scrollbar]:hidden"
        style={{ maskImage: fadeMask(clipped.left, clipped.right) }}
        onKeyDown={onKeyDown}
        onScroll={measure}
        onWheel={(e) => {
          // A plain mouse wheel scrolls the strip sideways, as in a browser.
          const list = e.currentTarget;
          if (list.scrollWidth > list.clientWidth && Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
            list.scrollLeft += e.deltaY;
          }
        }}
      >
        {tabs.map((t) => {
          const active = t.key === activeKey;
          const Icon = ICONS[t.kind];
          return (
            <div
              key={t.key}
              role="presentation"
              className={`group no-drag relative flex h-7 max-w-56 min-w-24 shrink items-center rounded-lg border transition-colors ${
                active
                  ? "border-line/80 bg-surface text-fg"
                  : "border-transparent text-fg-muted hover:bg-hover hover:text-fg"
              }`}
              onAuxClick={(e) => {
                if (e.button === 1) {
                  e.preventDefault();
                  onClose(t.key);
                }
              }}
              onMouseDown={(e) => {
                if (e.button === 1) {
                  e.preventDefault(); // no autoscroll
                }
              }}
            >
              <button
                id={`scan-tab-${t.key}`}
                role="tab"
                aria-selected={active}
                aria-controls={`scan-panel-${t.key}`}
                tabIndex={active ? 0 : -1}
                aria-keyshortcuts={isMac ? "Backspace" : "Delete"}
                aria-description={`${isMac ? "Delete" : "Delete key"} closes the tab`}
                title={displayName(t.title)}
                onClick={() => {
                  onSelect(t.key);
                }}
                className="flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-lg pr-1 pl-2.5 text-left text-[12px] font-medium outline-none focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)]"
              >
                {t.busy ? (
                  <LoaderCircle className="size-3.5 shrink-0 animate-spin text-accent" aria-label="Scanning" />
                ) : (
                  t.kind !== "new" && (
                    <Icon
                      className={`size-3.5 shrink-0 ${active ? "text-fg" : "text-fg-subtle"}`}
                      strokeWidth={1.75}
                      aria-hidden
                    />
                  )
                )}
                <span className="min-w-0 flex-1 truncate">
                  <Name text={t.label} />
                </span>
                {(t.kind === "saved" || t.kind === "remote") && (
                  <span className="sr-only">
                    {t.kind === "remote" ? "(saved scan from another computer)" : "(saved scan)"}
                  </span>
                )}
              </button>
              {/*
                For the mouse only, so the tab list holds only tabs: the
                keyboard closes the focused tab with Delete (⌫ on a Mac) or
                the window-wide close-tab shortcut. It never takes focus.
              */}
              <button
                tabIndex={-1}
                aria-hidden="true"
                data-close-tab
                title={`Close tab (${mod}W)`}
                onMouseDown={(e) => {
                  e.preventDefault();
                }}
                onClick={() => {
                  onClose(t.key);
                }}
                className={`mr-1 flex size-4.5 shrink-0 items-center justify-center rounded-md text-fg-subtle hover:bg-pressed hover:text-fg ${
                  active
                    ? "opacity-75 hover:opacity-100"
                    : "opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
                }`}
              >
                <X className="size-3" />
              </button>
            </div>
          );
        })}
      </div>
      {clipped.right && <ScrollButton dir={1} onClick={scrollBy} />}
      <button
        title={`New tab (${mod}T)`}
        aria-label="New tab"
        onClick={onNew}
        className="no-drag flex size-7 shrink-0 items-center justify-center rounded-lg text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
      >
        <Plus className="size-4" />
      </button>
      {/* Always some empty space to drag the window by. */}
      <div className="min-w-8 flex-1 self-stretch" />
      {memory >= MEMORY_WARNING && (
        <span
          role="status"
          className="no-drag flex shrink-0 items-center gap-1 rounded-md bg-rebuild-bg px-2 py-0.5 text-[11px] font-medium text-rebuild"
          title="The open scans take this much memory. Close tabs you no longer need to free it."
        >
          <MemoryStick className="size-3.5" /> {formatBytes(memory)} in memory
        </span>
      )}
    </div>
  );
}

/** Scrolls the strip by about a page, toward tabs clipped at that edge. For the mouse: arrows move between tabs. */
function ScrollButton({ dir, onClick }: { dir: -1 | 1; onClick: (dir: -1 | 1) => void }) {
  const Icon = dir < 0 ? ChevronLeft : ChevronRight;
  return (
    <button
      tabIndex={-1}
      aria-label={dir < 0 ? "Scroll tabs left" : "Scroll tabs right"}
      title={dir < 0 ? "More tabs to the left" : "More tabs to the right"}
      onMouseDown={(e) => {
        e.preventDefault();
      }}
      onClick={() => {
        onClick(dir);
      }}
      className="no-drag flex h-7 w-5 shrink-0 items-center justify-center rounded-md text-fg-muted hover:bg-hover hover:text-fg active:bg-pressed"
    >
      <Icon className="size-3.5" />
    </button>
  );
}
