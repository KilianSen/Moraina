import { useEffect } from "react";
import { FileClock, Folder, Globe, HardDrive, LoaderCircle, MemoryStick, Plus, X } from "lucide-react";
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

/**
 * One tab per open scan, in the title bar (Toolbar in Chrome.tsx), as in a
 * browser: click to show, middle-click or × to close, + for a new tab. It is
 * always there, an empty tab included ("New tab"), so nothing moves when
 * the first scan starts. The empty space is part of the window's drag area.
 * Keyboard: arrows move between tabs, Delete closes one; the window-wide
 * shortcuts are in App.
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
  // With more tabs than fit, the strip scrolls to the tab shown.
  useEffect(() => {
    document.getElementById(`scan-tab-${activeKey}`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [activeKey]);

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
      case "Delete":
        e.preventDefault();
        onClose(activeKey);
        return;
      default:
        return;
    }
    if (next) {
      e.preventDefault();
      onSelect(next.key);
      document.getElementById(`scan-tab-${next.key}`)?.focus();
    }
  };

  return (
    <div data-tab-strip className="flex min-w-0 flex-1 items-end gap-1 self-stretch">
      <div
        role="tablist"
        aria-label="Open scans"
        className="relative flex min-w-0 [scrollbar-width:none] items-end gap-0.5 overflow-x-auto overflow-y-hidden [&::-webkit-scrollbar]:hidden"
        onKeyDown={onKeyDown}
      >
        {tabs.map((t) => {
          const active = t.key === activeKey;
          const Icon = ICONS[t.kind];
          return (
            <div
              key={t.key}
              className={`group no-drag relative flex h-8 max-w-56 min-w-24 shrink items-center rounded-t-md border border-b-0 transition-colors ${
                active
                  ? "border-line bg-canvas text-fg"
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
                title={displayName(t.title)}
                onClick={() => {
                  onSelect(t.key);
                }}
                className="flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-t-md pr-1 pl-2.5 text-left text-[12px] font-medium outline-none focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)]"
              >
                {t.busy ? (
                  <LoaderCircle className="size-3.5 shrink-0 animate-spin text-accent" aria-label="Scanning" />
                ) : (
                  <Icon
                    className={`size-3.5 shrink-0 ${active ? "text-fg-muted" : "text-fg-subtle"}`}
                    strokeWidth={1.75}
                    aria-hidden
                  />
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
              <button
                tabIndex={-1}
                title={`Close tab (${mod}W)`}
                aria-label={`Close ${displayName(t.label)}`}
                onClick={() => {
                  onClose(t.key);
                }}
                className={`mr-1 flex size-5 shrink-0 items-center justify-center rounded text-fg-subtle hover:bg-pressed hover:text-fg ${
                  active ? "" : "opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
                }`}
              >
                <X className="size-3.5" />
              </button>
              {active && <span aria-hidden className="absolute inset-x-2 top-0 h-0.5 rounded-b bg-accent" />}
            </div>
          );
        })}
      </div>
      <button
        title={`New tab (${mod}T)`}
        aria-label="New tab"
        onClick={onNew}
        className="no-drag mb-1 flex size-7 shrink-0 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
      >
        <Plus className="size-4" />
      </button>
      {/* Always some empty space to drag the window by. */}
      <div className="min-w-8 flex-1 self-stretch" />
      {memory >= MEMORY_WARNING && (
        <span
          role="status"
          className="no-drag mb-2 flex shrink-0 items-center gap-1 rounded-md bg-amber-100 px-1.5 py-0.5 text-[11px] font-medium text-amber-800 dark:bg-amber-900/50 dark:text-amber-200"
          title="The open scans take this much memory. Close tabs you no longer need to free it."
        >
          <MemoryStick className="size-3.5" /> {formatBytes(memory)} in memory
        </span>
      )}
    </div>
  );
}
