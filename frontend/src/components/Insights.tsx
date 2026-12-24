import { useState } from "react";
import {
  Check,
  ChevronRight,
  Copy,
  EyeOff,
  File,
  Folder,
  Info,
  Lightbulb,
  LoaderCircle,
  Terminal,
  Trash2,
} from "lucide-react";
import { EmptyState } from "./EmptyState";
import { type Insight, type InsightGroup, type InsightItem, type InsightsInfo, type Mode, sizeOf } from "../lib/api";
import { formatAgo, formatBytes, formatCount } from "../lib/format";
import { SAFETY } from "../lib/safety";
import type { MenuItem } from "./ContextMenu";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { trashName } from "../lib/platform";

export interface InsightActions {
  scanning: boolean;
  /** Why nothing can be moved to the trash at all: the buttons go. */
  trashOff?: string;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number, extra?: MenuItem[]) => void;
  onTrash: (ids: number[]) => void;
  onError: (message: string) => void;
  onIgnore: (paths: string[]) => void;
}

interface Props extends InsightActions {
  info: InsightsInfo | undefined;
  mode: Mode;
  rootPath: string;
}

/** Roles of the items a finding suggests removing; the others are context. */
const REMOVABLE = new Set(["redundant", "copy", "member"]);
/**
 * Roles that may go all at once. Never "copy" (moving every copy would
 * lose the data) nor "member" (only the largest members are listed).
 */
const BULK = "redundant";
const ROLE_LABEL: Record<string, string> = {
  redundant: "",
  keep: "keep",
  copy: "copy",
  member: "",
  info: "",
};

/**
 * The Patterns view: what the cleanup heuristics found beyond the rules,
 * or why there is nothing (yet).
 */
export function Patterns(props: Props) {
  const { info } = props;
  if (!info) {
    return null;
  }
  if (!info.pending && (info.result?.groups ?? []).length === 0) {
    return (
      <EmptyState
        icon={Lightbulb}
        title="No patterns found in this folder"
        hint="Duplicated folders, old versions, forgotten downloads and the like show up here once the scan has finished."
      />
    );
  }
  return (
    <div className="h-full overflow-auto bg-canvas pt-3">
      <InsightGroups {...props} />
    </div>
  );
}

/** The cleanup heuristics: patterns that fixed rules cannot express. */
export function InsightGroups({ info, mode, rootPath, ...actions }: Props) {
  const [open, setOpen] = useState<Set<string>>(() => new Set());
  if (!info) {
    return null;
  }
  if (info.pending) {
    return (
      <div className="mx-3 mb-3 flex items-center gap-2 rounded-lg border border-dashed border-line px-3 py-2.5 text-[12px] text-fg-subtle">
        <LoaderCircle className="size-3.5 animate-spin" />
        Looking for duplicated folders, old versions and other patterns once the scan has finished.
      </div>
    );
  }
  const groups = info.result?.groups ?? [];
  if (groups.length === 0) {
    return null;
  }
  const toggle = (kind: string) => {
    setOpen((prev) => {
      const next = new Set(prev);
      if (!next.delete(kind)) {
        next.add(kind);
      }
      return next;
    });
  };
  return (
    <section aria-label="Patterns found" className="px-3 pb-3">
      <div className="flex items-baseline gap-2 px-1 pt-2 pb-2">
        <h2 className="text-[13px] font-semibold text-fg">Patterns found</h2>
        <span className="text-[12px] text-fg-subtle">
          Worked out from names, sizes and dates; no file was read.
          {info.result?.partial && " The search stopped early on this large folder: some may be missing."}
        </span>
        {info.stale && (
          <span
            className="ml-auto flex shrink-0 items-center gap-1 text-[11px] text-fg-subtle"
            title="The folder changed since these were worked out; updated results follow shortly."
          >
            <LoaderCircle className="size-3 animate-spin" aria-hidden />
            updating…
          </span>
        )}
      </div>
      <div className="space-y-2">
        {groups.map((g) => (
          <Group
            key={g.kind}
            group={g}
            mode={mode}
            rootPath={rootPath}
            open={open.has(g.kind)}
            onToggle={() => {
              toggle(g.kind);
            }}
            {...actions}
          />
        ))}
      </div>
    </section>
  );
}

interface GroupProps extends InsightActions {
  group: InsightGroup;
  mode: Mode;
  rootPath: string;
  open: boolean;
  onToggle: () => void;
}

function Group({ group: g, mode, rootPath, open, onToggle, ...actions }: GroupProps) {
  const safety = g.info ? null : SAFETY[g.safety];
  const findings = g.findings ?? [];
  return (
    <div className="rounded-lg border border-line bg-raised" data-insight={g.kind}>
      <button
        className="flex h-10 w-full items-center gap-2 rounded-lg px-3 text-left focus-ring hover:bg-hover"
        aria-expanded={open}
        onClick={onToggle}
      >
        <ChevronRight
          className={`size-4 shrink-0 text-fg-subtle transition-transform duration-100 ${open ? "rotate-90" : ""}`}
        />
        <span className="truncate font-semibold">{g.name}</span>
        {safety ? (
          <span
            className={`inline-flex shrink-0 items-center gap-1 rounded-full px-2 text-[11px] leading-[18px] font-medium ${safety.chip}`}
            title={safety.hint}
          >
            <span aria-hidden className="size-1.5 rounded-full bg-current" />
            {safety.label}
          </span>
        ) : (
          <span
            className="inline-flex shrink-0 items-center gap-1 rounded-full bg-sunken px-2 text-[11px] leading-[18px] font-medium text-fg-muted"
            title="For information: nothing here is suggested for removal"
          >
            <Info className="size-3" />
            Info
          </span>
        )}
        <span className="tabular ml-auto shrink-0 text-[12px] text-fg-subtle">{formatCount(g.count)} found</span>
        <span className="tabular w-20 shrink-0 text-right font-semibold">
          {g.info ? "" : formatBytes(sizeOf(g, mode))}
        </span>
      </button>
      <p className="px-3 pb-3 pl-9 text-[12px] leading-relaxed text-fg-muted">{g.description}</p>
      {open && (
        <div className="border-t border-line py-1">
          {findings.map((f) => (
            <Finding
              key={`${f.title}|${f.items?.[0]?.id ?? ""}`}
              finding={f}
              info={!!g.info}
              mode={mode}
              rootPath={rootPath}
              {...actions}
            />
          ))}
          {g.count > findings.length && (
            <div className="flex h-8 items-center pl-9 text-[12px] text-fg-subtle">
              {formatCount(g.count - findings.length)} smaller ones not listed
            </div>
          )}
        </div>
      )}
    </div>
  );
}

interface FindingProps extends InsightActions {
  finding: Insight;
  info: boolean;
  mode: Mode;
  rootPath: string;
}

function Finding({ finding: f, info, mode, rootPath, ...actions }: FindingProps) {
  const [open, setOpen] = useState(false);
  const items = f.items ?? [];
  const size = sizeOf(f, mode);
  const removable = items.filter((it) => it.role === BULK);
  return (
    <div className="border-b border-line last:border-b-0">
      <button
        className="flex w-full items-start gap-2 py-1.5 pr-3 pl-9 text-left focus-ring hover:bg-hover"
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
        }}
      >
        <ChevronRight
          className={`mt-0.5 size-3.5 shrink-0 text-fg-subtle transition-transform duration-100 ${open ? "rotate-90" : ""}`}
        />
        <span className="min-w-0 flex-1">
          <span className="block truncate font-medium" title={displayName(f.title)}>
            <Name text={f.title} />
          </span>
          <span className="block text-[12px] leading-snug text-fg-subtle">{f.note}</span>
        </span>
        <span className="tabular w-24 shrink-0 text-right">
          {size > 0 ? formatBytes(size) : <span className="text-fg-subtle">{formatBytes(f.total)}</span>}
          {info && size > 0 && <span className="block text-[11px] text-fg-subtle">estimate</span>}
        </span>
      </button>
      {open && (
        <div className="space-y-2 pr-3 pb-2 pl-14">
          {items.length > 0 && (
            <div role="list" aria-label={f.title}>
              {items.map((it) => (
                <ItemRow key={it.id} item={it} mode={mode} rootPath={rootPath} {...actions} />
              ))}
            </div>
          )}
          {(f.commands ?? []).map((c, i) => (
            <div key={c.label} className="text-[12px] text-fg-muted">
              <div className="mb-1">
                {i + 1}. {c.label}
              </div>
              {c.command && <CommandBlock command={c.command} onError={actions.onError} />}
            </div>
          ))}
          {removable.length > 1 && !actions.trashOff && (
            <button
              className="inline-flex h-7 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 text-[12px] font-medium text-fg focus-ring enabled:hover:border-danger/40 enabled:hover:bg-danger/8 enabled:hover:text-danger-text disabled:cursor-not-allowed disabled:opacity-45"
              disabled={actions.scanning}
              title={
                actions.scanning
                  ? `Wait for the scan to finish before moving items to the ${trashName}.`
                  : "Asks for confirmation first"
              }
              onClick={() => {
                actions.onTrash(removable.map((it) => it.id));
              }}
            >
              <Trash2 className="size-3.5 text-danger-text" />
              Move the {formatCount(removable.length)} marked items to the {trashName}…
            </button>
          )}
        </div>
      )}
    </div>
  );
}

function ItemRow({
  item: it,
  mode,
  rootPath,
  scanning,
  trashOff,
  onSelect,
  onContextMenu,
  onTrash,
  onIgnore,
}: InsightActions & { item: InsightItem; mode: Mode; rootPath: string }) {
  const Icon = it.isDir ? Folder : File;
  const rel = it.path.startsWith(rootPath) ? it.path.slice(rootPath.length).replace(/^[\\/]/, "") : it.path;
  const removable = REMOVABLE.has(it.role);
  const role = ROLE_LABEL[it.role] ?? "";
  const grew = it.growth ?? null;
  return (
    <div
      role="listitem"
      tabIndex={0}
      className="group flex h-8 cursor-default items-center gap-2 rounded-md px-2 outline-none hover:bg-hover focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)]"
      onClick={() => {
        onSelect(it.id);
      }}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) {
          return; // a key on one of the row's buttons
        }
        if (e.key === "Enter") {
          onSelect(it.id);
        } else if ((e.key === "Delete" || (e.key === "Backspace" && e.metaKey)) && removable && !trashOff) {
          e.preventDefault();
          onTrash([it.id]);
        }
      }}
      onContextMenu={(e) => {
        onContextMenu(
          e,
          it.id,
          removable
            ? [
                {
                  label: "Don't show again",
                  icon: EyeOff,
                  separatorBefore: true,
                  onSelect: () => {
                    onIgnore([it.path]);
                  },
                },
              ]
            : undefined,
        );
      }}
    >
      <Icon
        className={`size-4 shrink-0 ${it.isDir ? "fill-folder/25 text-folder" : "text-fg-subtle"}`}
        strokeWidth={1.75}
      />
      <span className="min-w-0 flex-1 truncate" title={displayName(it.path)}>
        <Name text={rel || "."} />
      </span>
      {role && (
        <span className="shrink-0 rounded-full bg-sunken px-1.5 text-[11px] leading-[16px] text-fg-muted">{role}</span>
      )}
      {grew !== null && grew !== 0 && (
        <span className="tabular shrink-0 text-[12px] text-grow" title="Growth since the scan it is compared with">
          {grew > 0 ? "+" : ""}
          {formatBytes(grew)}
        </span>
      )}
      <span className="tabular shrink-0 text-[12px] text-fg-subtle">{it.newest > 0 ? formatAgo(it.newest) : ""}</span>
      <span className="tabular w-20 shrink-0 text-right">{formatBytes(sizeOf(it, mode))}</span>
      {removable && (
        <>
          <button
            className="flex size-6 shrink-0 items-center justify-center rounded-md text-fg-subtle opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100 hover:bg-hover hover:text-fg focus-visible:opacity-100"
            title="Don't show again (Settings > Cleanup lists hidden matches)"
            aria-label={`Don't show ${displayName(it.path)} again`}
            onClick={(e) => {
              e.stopPropagation();
              onIgnore([it.path]);
            }}
          >
            <EyeOff className="size-3.5" />
          </button>
          {!trashOff && (
            <button
              className="flex size-6 shrink-0 items-center justify-center rounded-md text-fg-subtle opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100 hover:bg-danger/12 hover:text-danger-text focus-visible:opacity-100 disabled:hover:bg-transparent"
              disabled={scanning}
              title={`Move to the ${trashName}…`}
              aria-label={`Move ${displayName(it.path)} to the ${trashName}`}
              onClick={(e) => {
                e.stopPropagation();
                onTrash([it.id]);
              }}
            >
              <Trash2 className="size-3.5" />
            </button>
          )}
        </>
      )}
    </div>
  );
}

/** A command to copy, possibly several lines (diskpart). Never run by DiskVis. */
export function CommandBlock({ command, onError }: { command: string; onError: (message: string) => void }) {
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
    <div className="flex items-start gap-2 rounded-md border border-line bg-sunken py-1 pr-1 pl-2.5 font-mono text-[12px] text-fg">
      <Terminal className="mt-1 size-3.5 shrink-0 text-fg-subtle" />
      <pre className="min-w-0 flex-1 py-0.5 break-all whitespace-pre-wrap select-text">{command}</pre>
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
