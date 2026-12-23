import { useState } from "react";
import { Check, ChevronRight, Copy, File, Folder, Terminal, Trash2 } from "lucide-react";
import { type CleanupGroup, type Mode, sizeOf } from "../lib/api";
import { formatAge, formatAgo, formatBytes, formatCount } from "../lib/format";
import { SAFETY } from "../lib/safety";

const trashName = navigator.userAgent.includes("Windows") ? "Recycle Bin" : "Trash";

interface Actions {
  /** True while a scan runs: nothing can be moved to the trash yet. */
  scanning: boolean;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** Asks for confirmation, then moves the nodes to the trash. */
  onTrash: (ids: number[]) => void;
  /** Like onTrash, but for folders that must stay: moves what is inside them. */
  onEmpty: (ids: number[]) => void;
  onError: (message: string) => void;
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
      <div className="flex h-full items-center justify-center text-zinc-500">Nothing recognized in this folder.</div>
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
    <div className="h-full overflow-auto">
      <div className="px-4 pt-3 pb-2 text-[12px] text-zinc-500 dark:text-zinc-400">
        <span className="font-semibold text-zinc-900 dark:text-white">{formatBytes(total)}</span> recognized in{" "}
        {formatCount(groups.length)} {groups.length === 1 ? "category" : "categories"}. Items go to the {trashName} only
        after you confirm.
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
}: GroupProps) {
  const safety = SAFETY[g.rule.safety];
  const items = g.items ?? [];
  // Temp folders, the Recycle Bin and the like are emptied, never removed.
  const contentsOnly = g.rule.contentsOnly;
  const remove = contentsOnly ? onEmpty : onTrash;
  const staleSize = mode === "alloc" ? g.staleAlloc : g.staleSize;

  return (
    <div className="rounded-lg border border-zinc-200 bg-white dark:border-zinc-800 dark:bg-zinc-900">
      <button
        className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-sky-500"
        aria-expanded={open}
        onClick={onToggle}
      >
        <ChevronRight
          className={`size-3.5 shrink-0 text-zinc-500 transition-transform duration-100 ${open ? "rotate-90" : ""}`}
        />
        <span className="truncate font-medium text-zinc-900 dark:text-white">{g.rule.name}</span>
        <span
          className={`shrink-0 rounded px-1.5 text-[10px] leading-4 font-semibold uppercase ${safety.chip}`}
          title={safety.hint}
        >
          {safety.label}
        </span>
        <span className="tabular ml-auto shrink-0 text-[12px] text-zinc-500 dark:text-zinc-400">
          {formatCount(g.count)} {g.count === 1 ? "match" : "matches"}
        </span>
        <span className="tabular w-20 shrink-0 text-right font-semibold">{formatBytes(sizeOf(g, mode))}</span>
      </button>
      <div className="space-y-1.5 px-3 pb-2.5 pl-8.5 text-[12px] text-zinc-600 dark:text-zinc-400">
        <p>{g.rule.description}</p>
        <p className="text-zinc-600 dark:text-zinc-500">
          {g.stale > 0 ? (
            <>
              <span className="font-medium text-zinc-700 dark:text-zinc-300">
                {g.stale === g.count ? "All" : `${formatCount(g.stale)} of ${formatCount(g.count)}`} untouched for 6+
                months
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
            className="inline-flex items-center gap-1.5 rounded-md border border-zinc-300 px-2 py-0.5 text-[12px] font-medium text-rose-700 hover:bg-rose-500/10 disabled:opacity-40 disabled:hover:bg-transparent dark:border-zinc-700 dark:text-rose-300"
            disabled={scanning}
            title={scanning ? SCAN_HINT : `Asks for confirmation first`}
            onClick={() => {
              remove(items.map((it) => it.id));
            }}
          >
            <Trash2 className="size-3.5" />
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
        <div className="border-t border-zinc-200 py-1 dark:border-zinc-800">
          {items.map((it) => {
            const Icon = it.isDir ? Folder : File;
            const rel = it.path.startsWith(rootPath) ? it.path.slice(rootPath.length).replace(/^[\\/]/, "") : it.path;
            return (
              <div
                key={it.id}
                data-item=""
                tabIndex={0}
                className={`group flex cursor-default items-center gap-2 py-1 pr-2 pl-8.5 outline-none focus-visible:shadow-[inset_0_0_0_1px_var(--color-sky-500)] ${
                  it.id === selectedId
                    ? "bg-sky-500/15 dark:bg-sky-400/15"
                    : "hover:bg-zinc-200/50 dark:hover:bg-zinc-800/60"
                }`}
                onFocus={() => {
                  onSelect(it.id);
                }}
                onContextMenu={(e) => {
                  onContextMenu(e, it.id);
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
                  className={`size-4 shrink-0 ${it.isDir ? "text-amber-500 dark:text-amber-400" : "text-zinc-400"}`}
                  strokeWidth={1.75}
                />
                <span className="min-w-0 flex-1 truncate" title={it.path}>
                  <bdi>{rel || "."}</bdi>
                </span>
                <span className="tabular shrink-0 text-[11px] text-zinc-600 dark:text-zinc-400">
                  {it.newest > 0 ? formatAge(it.newest) : ""}
                </span>
                <span className="tabular w-20 shrink-0 text-right">{formatBytes(sizeOf(it, mode))}</span>
                <button
                  className="flex size-6 shrink-0 items-center justify-center rounded text-zinc-500 opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100 hover:bg-rose-500/15 hover:text-rose-700 focus-visible:opacity-100 disabled:hover:bg-transparent disabled:hover:text-zinc-500 dark:hover:text-rose-300"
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
            <div className="py-1 pl-8.5 text-[12px] text-zinc-500 italic">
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
    <div className="flex items-center gap-2 rounded-md bg-zinc-100 px-2 py-1 font-mono text-[11.5px] text-zinc-700 dark:bg-zinc-800 dark:text-zinc-300">
      <Terminal className="size-3.5 shrink-0 text-zinc-500" />
      <code className="min-w-0 flex-1 truncate select-text" title={command}>
        {command}
      </code>
      <button
        className="flex size-6 shrink-0 items-center justify-center rounded text-zinc-500 hover:bg-zinc-200 hover:text-zinc-800 dark:hover:bg-zinc-700 dark:hover:text-zinc-100"
        title="Copy command"
        aria-label="Copy command"
        onClick={copy}
      >
        {copied ? <Check className="size-3.5 text-emerald-500" /> : <Copy className="size-3.5" />}
      </button>
    </div>
  );
}
