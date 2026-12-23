import { useState } from "react";
import { Check, ChevronRight, Copy, File, Folder, Terminal } from "lucide-react";
import { type CleanupGroup, type Mode, sizeOf } from "../lib/api";
import { formatAge, formatAgo, formatBytes, formatCount } from "../lib/format";
import { SAFETY } from "../lib/safety";

interface Props {
  groups: CleanupGroup[] | undefined;
  mode: Mode;
  rootPath: string;
  selectedId: number;
  onSelect: (id: number) => void;
}

/** Recognized kinds of space under the focused folder, grouped by rule. */
export function Cleanup({ groups, mode, rootPath, selectedId, onSelect }: Props) {
  const [open, setOpen] = useState<Set<string>>(() => new Set());

  if (!groups) {
    return null;
  }
  if (groups.length === 0) {
    return (
      <div className="flex h-full items-center justify-center text-zinc-400">Nothing recognized in this folder.</div>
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
        {formatCount(groups.length)} {groups.length === 1 ? "category" : "categories"}. Nothing is deleted from here.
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
            onSelect={onSelect}
          />
        ))}
      </div>
    </div>
  );
}

interface GroupProps {
  group: CleanupGroup;
  mode: Mode;
  rootPath: string;
  open: boolean;
  selectedId: number;
  onToggle: () => void;
  onSelect: (id: number) => void;
}

function Group({ group: g, mode, rootPath, open, selectedId, onToggle, onSelect }: GroupProps) {
  const safety = SAFETY[g.rule.safety];
  const items = g.items ?? [];
  const staleSize = mode === "alloc" ? g.staleAlloc : g.staleSize;

  return (
    <div className="rounded-lg border border-zinc-200 bg-white dark:border-zinc-800 dark:bg-zinc-900">
      <button className="flex w-full items-center gap-2 px-3 py-2 text-left" onClick={onToggle}>
        <ChevronRight
          className={`size-3.5 shrink-0 text-zinc-400 transition-transform duration-100 ${open ? "rotate-90" : ""}`}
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
        <p className="text-zinc-500">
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
        {g.rule.command && <CommandLine command={g.rule.command} />}
      </div>
      {open && (
        <div className="border-t border-zinc-200 py-1 dark:border-zinc-800">
          {items.map((it) => {
            const Icon = it.isDir ? Folder : File;
            const rel = it.path.startsWith(rootPath) ? it.path.slice(rootPath.length).replace(/^[\\/]/, "") : it.path;
            return (
              <div
                key={it.id}
                className={`flex cursor-default items-center gap-2 py-1 pr-3 pl-8.5 ${
                  it.id === selectedId
                    ? "bg-sky-500/15 dark:bg-sky-400/15"
                    : "hover:bg-zinc-200/50 dark:hover:bg-zinc-800/60"
                }`}
                onMouseDown={() => {
                  onSelect(it.id);
                }}
              >
                <Icon
                  className={`size-4 shrink-0 ${it.isDir ? "text-amber-500 dark:text-amber-400" : "text-zinc-400"}`}
                  strokeWidth={1.75}
                />
                <span className="min-w-0 flex-1 truncate" title={it.path}>
                  {rel || "."}
                </span>
                <span className="tabular shrink-0 text-[11px] text-zinc-500 dark:text-zinc-400">
                  {it.newest > 0 ? formatAge(it.newest) : ""}
                </span>
                <span className="tabular w-20 shrink-0 text-right">{formatBytes(sizeOf(it, mode))}</span>
              </div>
            );
          })}
          {g.count > items.length && (
            <div className="py-1 pl-8.5 text-[12px] text-zinc-400 italic">
              {formatCount(g.count - items.length)} smaller matches not listed
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/** The proper cleanup command for a rule, with a copy button. */
function CommandLine({ command }: { command: string }) {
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
        console.error(e);
      },
    );
  };
  return (
    <div className="flex items-center gap-2 rounded-md bg-zinc-100 px-2 py-1 font-mono text-[11.5px] text-zinc-700 dark:bg-zinc-800 dark:text-zinc-300">
      <Terminal className="size-3.5 shrink-0 text-zinc-400" />
      <code className="min-w-0 flex-1 truncate" title={command}>
        {command}
      </code>
      <button
        className="flex size-6 shrink-0 items-center justify-center rounded text-zinc-500 hover:bg-zinc-200 hover:text-zinc-800 dark:hover:bg-zinc-700 dark:hover:text-zinc-100"
        title="Copy command"
        onClick={copy}
      >
        {copied ? <Check className="size-3.5 text-emerald-500" /> : <Copy className="size-3.5" />}
      </button>
    </div>
  );
}
