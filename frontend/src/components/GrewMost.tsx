import { useId, useRef } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { File, Folder, TrendingUp } from "lucide-react";
import { type GrowthItem, type Mode, sizeOf } from "../lib/api";
import { formatBytes, middleEllipsis } from "../lib/format";
import { formatDelta } from "../lib/snapshots";
import { EmptyState } from "./EmptyState";
import { NewChip } from "./CompareCells";
import { Name } from "./Name";
import { displayName } from "../lib/display";

const ROW_HEIGHT = 42;

interface Props {
  items: GrowthItem[] | undefined;
  mode: Mode;
  rootPath: string;
  selectedId: number;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** Delete (Cmd+Backspace on macOS) on the selected item. */
  onTrash?: (id: number) => void;
  /** Double-click on a folder: shows it in the right-hand panel. */
  onOpen?: (id: number) => void;
}

/**
 * What grew most since the baseline: files that grew or are new, new folders,
 * and folders whose growth is spread over many items.
 */
export function GrewMost({ items, mode, rootPath, selectedId, onSelect, onContextMenu, onTrash, onOpen }: Props) {
  const uid = useId();
  const scrollRef = useRef<HTMLDivElement>(null);
  const list = items ?? [];
  const virtualizer = useVirtualizer({
    count: list.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: 10,
  });
  const largest = list[0] ? sizeOf(list[0].change, mode) : 0;

  if (items?.length === 0) {
    return <EmptyState icon={TrendingUp} title="Nothing grew" hint="No file or folder here is larger than before." />;
  }

  const selectedIndex = list.findIndex((f) => f.id === selectedId);
  const select = (index: number) => {
    const i = Math.max(0, Math.min(list.length - 1, index));
    const f = list[i];
    if (f) {
      onSelect(f.id);
      virtualizer.scrollToIndex(i, { align: "auto" });
    }
  };
  const onKeyDown = (e: React.KeyboardEvent) => {
    const step = { ArrowDown: 1, ArrowUp: -1, PageDown: 10, PageUp: -10 }[e.key];
    if (step !== undefined) {
      select(selectedIndex < 0 ? 0 : selectedIndex + step);
    } else if (e.key === "Home") {
      select(0);
    } else if (e.key === "End") {
      select(list.length - 1);
    } else if ((e.key === "Delete" || (e.key === "Backspace" && e.metaKey)) && onTrash && selectedIndex >= 0) {
      onTrash(selectedId);
    } else {
      return;
    }
    e.preventDefault();
  };
  const selected = list[selectedIndex];

  return (
    <div className="flex h-full flex-col">
      <div className="flex h-7 shrink-0 items-center border-b border-line bg-canvas px-3 text-[12px] text-fg-muted">
        Files and new folders that grew, and folders whose growth is spread over many items
      </div>
      <div
        ref={scrollRef}
        tabIndex={0}
        role="listbox"
        aria-label="What grew most"
        aria-activedescendant={selected ? `${uid}grew-${selected.id}` : undefined}
        onKeyDown={onKeyDown}
        className="group min-h-0 flex-1 overflow-auto outline-none"
      >
        <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((v) => {
            const f = list[v.index];
            if (!f) {
              return null;
            }
            const growth = sizeOf(f.change, mode);
            const dir = f.dir.startsWith(rootPath) ? f.dir.slice(rootPath.length).replace(/^[\\/]/, "") : f.dir;
            const Icon = f.isDir ? Folder : File;
            return (
              <div
                key={f.id}
                id={`${uid}grew-${f.id}`}
                role="option"
                aria-selected={f.id === selectedId}
                className={`absolute left-0 flex w-full cursor-default items-center gap-3 border-b border-line/60 px-3 ${
                  f.id === selectedId
                    ? "bg-select group-focus:bg-select-focus group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)]"
                    : "hover:bg-hover"
                }`}
                style={{ top: v.start, height: ROW_HEIGHT }}
                onMouseDown={() => {
                  onSelect(f.id);
                }}
                onDoubleClick={() => {
                  if (f.isDir) {
                    onOpen?.(f.id);
                  }
                }}
                onContextMenu={(e) => {
                  onContextMenu(e, f.id);
                }}
              >
                {f.id === selectedId && (
                  <span aria-hidden className="absolute top-2 bottom-2 left-0.5 w-[3px] rounded-full bg-accent" />
                )}
                <span className="tabular w-7 shrink-0 text-right text-[12px] text-fg-subtle">{v.index + 1}</span>
                <Icon
                  className={`size-4 shrink-0 ${f.isDir ? "fill-folder/25 text-folder" : "text-fg-subtle"}`}
                  strokeWidth={1.75}
                />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span className="truncate" title={displayName(f.name)}>
                      <Name text={f.name} />
                    </span>
                    {f.change.new && <NewChip />}
                  </div>
                  <div className="truncate text-[12px] text-fg-subtle" title={displayName(f.dir)}>
                    <Name text={middleEllipsis(dir || ".", 72)} />
                  </div>
                </div>
                <div className="hidden w-24 shrink-0 lg:block">
                  <div className="h-1.5 overflow-hidden rounded-full bg-track">
                    <div
                      className="h-full rounded-full bg-grow/70"
                      style={{ width: `${largest ? (growth / largest) * 100 : 0}%` }}
                    />
                  </div>
                </div>
                <span className="tabular w-20 shrink-0 text-right font-medium text-grow">{formatDelta(growth)}</span>
                <span className="tabular w-20 shrink-0 text-right text-fg-muted" title="Size now">
                  {formatBytes(sizeOf(f, mode))}
                </span>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
