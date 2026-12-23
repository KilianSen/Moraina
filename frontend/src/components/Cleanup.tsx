import { useState } from "react";
import { Check, ChevronRight, Copy, EyeOff, File, Folder, SearchCheck, Terminal, Trash2 } from "lucide-react";
import { type CleanupGroup, type Mode, sizeOf } from "../lib/api";
import { formatAge, formatAgo, formatBytes, formatCount } from "../lib/format";
import { SAFETY } from "../lib/safety";
import { EmptyState } from "./EmptyState";
import type { MenuItem } from "./ContextMenu";

const trashName = navigator.userAgent.includes("Windows") ? "Recycle Bin" : "Trash";

interface Actions {
  /** True while a scan runs: nothing can be moved to the trash yet. */
  scanning: boolean;
  onSelect: (id: number) => void;
  /** Opens the item menu; extra items go at its end. */
  onContextMenu: (e: React.MouseEvent, id: number, extra?: MenuItem[]) => void;
  /** Asks for confirmation, then moves the nodes to the trash. */
  onTrash: (ids: number[]) => void;
  /** Like onTrash, but for folders that must stay: moves what is inside them. */
  onEmpty: (ids: number[]) => void;
  onError: (message: string) => void;
  /** Hides a match from now on (Settings > Cleanup lists it). */
  onIgnore: (path: string) => void;
  /** How long a match must be untouched to count as stale (Settings > Cleanup). */
  staleMonths: number;
}

interface Props extends Actions {
  groups: CleanupGroup[] | undefined;
  mode: Mode;
  rootPath: string;
  selectedId: number;
}

/** Recognized kinds of space under the focused folder, grouped by rule. */
export function Cleanup({ groups, mode, rootPath, selectedId, ...actions }: Props) {
  const [open, setOpen] = useState<Set<string>>(() => new Set());

  if (!groups) {
    return null;
  }
  if (groups.length === 0) {
    return (
      <EmptyState
        icon={SearchCheck}
        title="Nothing recognized in this folder"
        hint="Caches, build output, installers and the like show up here."
      />
    );
  }

  const total = groups.reduce((sum, g) => sum + sizeOf(g, mode), 0);
  const toggle = (id: string) => {
    setOpen((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) {
        next.add(id);
      }
      return next;
    });
  };

  return (
    <div className="h-full overflow-auto bg-canvas">
      <div className="px-4 pt-3.5 pb-3">
        <div className="tabular text-[15px] text-fg">
          <span className="font-semibold">{formatBytes(total)}</span>
          <span className="text-fg-muted">
            {" "}
            recognized in {formatCount(groups.length)} {groups.length === 1 ? "category" : "categories"}
          </span>
        </div>
        <div className="mt-0.5 text-[12px] text-fg-subtle">Items go to the {trashName} only after you confirm.</div>
      </div>
      <div className="space-y-2 px-3 pb-3">
        {groups.map((g) => (
          <Group
            key={g.rule.id}
            group={g}
            mode={mode}
            rootPath={rootPath}
            open={open.has(g.rule.id)}
            selectedId={selectedId}
            onToggle={() => {
              toggle(g.rule.id);
            }}
            {...actions}
          />
        ))}
      </div>
    </div>
  );
}

interface GroupProps extends Actions {
  group: CleanupGroup;
  mode: Mode;
  rootPath: string;
  open: boolean;
  selectedId: number;
  onToggle: () => void;
}

const SCAN_HINT = `Wait for the scan to finish before moving items to the ${trashName}.`;

/** Moves keyboard focus to the previous or next item row. */
function focusSibling(el: HTMLElement, forward: boolean) {
  const next = forward ? el.nextElementSibling : el.previousElementSibling;
  if (next instanceof HTMLElement && next.dataset.item !== undefined) {
    next.focus();
  }
}

function Group({
  group: g,
  mode,
  rootPath,
  open,
  selectedId,
  onToggle,
  scanning,
  onSelect,
  onContextMenu,
  onTrash,
  onEmpty,
  onError,
  onIgnore,
  staleMonths,
}: GroupProps) {
  const safety = SAFETY[g.rule.safety];
  const items = g.items ?? [];
  // Temp folders, the Recycle Bin and the like are emptied, never removed.
  const contentsOnly = g.rule.contentsOnly;
  const remove = contentsOnly ? onEmpty : onTrash;
  const staleSize = mode === "alloc" ? g.staleAlloc : g.staleSize;

  return (
    <div className="rounded-lg border border-line bg-raised">
      <button
        className="flex h-10 w-full items-center gap-2 rounded-lg px-3 text-left focus-ring hover:bg-hover"
        aria-expanded={open}
        onClick={onToggle}
      >
        <ChevronRight
          className={`size-4 shrink-0 text-fg-subtle transition-transform duration-100 ${open ? "rotate-90" : ""}`}
        />
        <span className="truncate font-semibold">{g.rule.name}</span>
        <span
          className={`inline-flex shrink-0 items-center gap-1 rounded-full px-2 text-[11px] leading-[18px] font-medium ${safety.chip}`}
          title={safety.hint}
        >
          <span aria-hidden className="size-1.5 rounded-full bg-current" />
          {safety.label}
        </span>
        <span className="tabular ml-auto shrink-0 text-[12px] text-fg-subtle">
          {formatCount(g.count)} {g.count === 1 ? "match" : "matches"}
        </span>
        <span className="tabular w-20 shrink-0 text-right font-semibold">{formatBytes(sizeOf(g, mode))}</span>
      </button>
      <div className="space-y-2 px-3 pb-3 pl-9 text-[12px] text-fg-muted">
        <p className="leading-relaxed">{g.rule.description}</p>
        <p className="text-fg-subtle">
          {g.stale > 0 ? (
            <>
              <span className="font-medium text-fg-muted">
                {g.stale === g.count ? "All" : `${formatCount(g.stale)} of ${formatCount(g.count)}`} untouched for{" "}
                {staleMonths}+ {staleMonths === 1 ? "month" : "months"}
              </span>{" "}
              ({formatBytes(staleSize)})
            </>
          ) : (
            g.newest > 0 && <>Last changed {formatAgo(g.newest)}</>
          )}
        </p>
        {g.rule.command && <CommandLine command={g.rule.command} onError={onError} />}
        {items.length > 0 && (
          <button
            className="inline-flex h-7 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 text-[12px] font-medium text-fg focus-ring hover:border-danger/40 hover:bg-danger/8 hover:text-danger-text active:bg-danger/12 disabled:pointer-events-none disabled:opacity-45"
            disabled={scanning}
            title={scanning ? SCAN_HINT : `Asks for confirmation first`}
            onClick={() => {
              remove(items.map((it) => it.id));
            }}
          >
            <Trash2 className="size-3.5 text-danger-text" />
            {contentsOnly
              ? `Move the contents to the ${trashName}…`
              : items.length === 1
                ? `Move it to the ${trashName}…`
                : g.count > items.length
                  ? `Move the ${formatCount(items.length)} largest to the ${trashName}…`
                  : `Move all ${formatCount(items.length)} to the ${trashName}…`}
          </button>
        )}
      </div>
      {open && (
        <div className="border-t border-line py-1">
          {items.map((it) => {
            const Icon = it.isDir ? Folder : File;
            const rel = it.path.startsWith(rootPath) ? it.path.slice(rootPath.length).replace(/^[\\/]/, "") : it.path;
            return (
              <div
                key={it.id}
                data-item=""
                tabIndex={0}
                className={`group flex h-8 cursor-default items-center gap-2 pr-2 pl-9 outline-none focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)] ${
                  it.id === selectedId ? "bg-select" : "hover:bg-hover"
                }`}
                onFocus={() => {
                  onSelect(it.id);
                }}
                onContextMenu={(e) => {
                  onContextMenu(e, it.id, [
                    {
                      label: "Don't show again",
                      icon: EyeOff,
                      separatorBefore: true,
                      onSelect: () => {
                        onIgnore(it.path);
                      },
                    },
                  ]);
                }}
                onKeyDown={(e) => {
                  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                    e.preventDefault();
                    focusSibling(e.currentTarget, e.key === "ArrowDown");
                  } else if (e.key === "Delete" || (e.key === "Backspace" && e.metaKey)) {
                    e.preventDefault();
                    remove([it.id]);
                  }
                }}
              >
                <Icon
                  className={`size-4 shrink-0 ${it.isDir ? "fill-folder/25 text-folder" : "text-fg-subtle"}`}
                  strokeWidth={1.75}
                />
                <span className="min-w-0 flex-1 truncate" title={it.path}>
                  <bdi>{rel || "."}</bdi>
                </span>
                <span className="tabular shrink-0 text-[12px] text-fg-subtle">
                  {it.newest > 0 ? formatAge(it.newest) : ""}
                </span>
                <span className="tabular w-20 shrink-0 text-right">{formatBytes(sizeOf(it, mode))}</span>
                <button
                  className="flex size-6 shrink-0 items-center justify-center rounded-md text-fg-subtle opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100 hover:bg-hover hover:text-fg focus-visible:opacity-100"
                  tabIndex={-1}
                  title="Don't show again (Settings > Cleanup lists hidden matches)"
                  aria-label={`Don't show ${it.path} again`}
                  onClick={() => {
                    onIgnore(it.path);
                  }}
                >
                  <EyeOff className="size-3.5" />
                </button>
                <button
                  className="flex size-6 shrink-0 items-center justify-center rounded-md text-fg-subtle opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100 hover:bg-danger/12 hover:text-danger-text focus-visible:opacity-100 disabled:hover:bg-transparent disabled:hover:text-fg-subtle"
                  tabIndex={-1}
                  disabled={scanning}
                  title={
                    scanning
                      ? SCAN_HINT
                      : contentsOnly && it.isDir
                        ? `Move the contents to the ${trashName}…`
                        : `Move to the ${trashName}…`
                  }
                  aria-label={`Move ${contentsOnly && it.isDir ? "the contents of " : ""}${it.path} to the ${trashName}`}
                  onClick={() => {
                    remove([it.id]);
                  }}
                >
                  <Trash2 className="size-3.5" />
                </button>
              </div>
            );
          })}
          {g.count > items.length && (
            <div className="flex h-8 items-center pl-9 text-[12px] text-fg-subtle">
              {formatCount(g.count - items.length)} smaller matches not listed
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/** The proper cleanup command for a rule, with a copy button. */
function CommandLine({ command, onError }: { command: string; onError: (message: string) => void }) {
  const [copied, setCopied] = useState(false);
  const copy = () => {
    navigator.clipboard.writeText(command).then(
      () => {
        setCopied(true);
        window.setTimeout(() => {
          setCopied(false);
        }, 1500);
      },
      (e: unknown) => {
        onError(`Could not copy the command: ${e instanceof Error ? e.message : String(e)}`);
      },
    );
  };
  return (
    <div className="flex h-8 items-center gap-2 rounded-md border border-line bg-sunken pr-1 pl-2.5 font-mono text-[12px] text-fg">
      <Terminal className="size-3.5 shrink-0 text-fg-subtle" />
      <code className="min-w-0 flex-1 truncate select-text" title={command}>
        {command}
      </code>
      <button
        className="flex size-6 shrink-0 items-center justify-center rounded-md text-fg-subtle focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
        title="Copy command"
        aria-label="Copy command"
        onClick={copy}
      >
        {copied ? <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" /> : <Copy className="size-3.5" />}
      </button>
    </div>
  );
}
