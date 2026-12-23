import { useEffect, useRef } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { File, FileSearch } from "lucide-react";
import { type FileItem, type Mode, sizeOf } from "../lib/api";
import { formatBytes, formatDate } from "../lib/format";
import { EmptyState } from "./EmptyState";

/** Row heights for the comfortable and compact densities (Settings > Display). */
const ROW_HEIGHT = 42;
const ROW_HEIGHT_COMPACT = 34;

interface Props {
  files: FileItem[] | undefined;
  mode: Mode;
  rootPath: string;
  selectedId: number;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** Delete (Cmd+Backspace on macOS) on the selected file. */
  onTrash: (id: number) => void;
  /** Compact rows (Settings > Display > Row density). */
  dense?: boolean;
}

export function TopFiles({
  files,
  mode,
  rootPath,
  selectedId,
  onSelect,
  onContextMenu,
  onTrash,
  dense = false,
}: Props) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const list = files ?? [];
  const rowHeight = dense ? ROW_HEIGHT_COMPACT : ROW_HEIGHT;
  const virtualizer = useVirtualizer({
    count: list.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => rowHeight,
    overscan: 10,
  });
  useEffect(() => {
    virtualizer.measure(); // the row height changed
  }, [rowHeight, virtualizer]);
  const largest = list[0] ? sizeOf(list[0], mode) : 0;

  if (files?.length === 0) {
    return <EmptyState icon={FileSearch} title="No files in this folder" />;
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
    switch (e.key) {
      case "ArrowDown":
        select(selectedIndex + 1);
        break;
      case "ArrowUp":
        select(selectedIndex < 0 ? 0 : selectedIndex - 1);
        break;
      case "PageDown":
        select(selectedIndex + 10);
        break;
      case "PageUp":
        select(selectedIndex - 10);
        break;
      case "Home":
        select(0);
        break;
      case "End":
        select(list.length - 1);
        break;
      case "Delete":
      case "Backspace":
        if (e.key === "Backspace" && !e.metaKey) {
          return;
        }
        if (selectedIndex >= 0) {
          onTrash(selectedId);
        }
        break;
      default:
        return;
    }
    e.preventDefault();
  };
  const selected = list[selectedIndex];

  return (
    <div
      ref={scrollRef}
      tabIndex={0}
      role="listbox"
      aria-label="Largest files"
      aria-activedescendant={selected ? `file-${selected.id}` : undefined}
      onKeyDown={onKeyDown}
      className="group h-full overflow-auto outline-none"
    >
      <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((v) => {
          const f = list[v.index];
          if (!f) {
            return null;
          }
          const size = sizeOf(f, mode);
          const dir = f.dir.startsWith(rootPath) ? f.dir.slice(rootPath.length).replace(/^[\\/]/, "") : f.dir;
          return (
            <div
              key={f.id}
              id={`file-${f.id}`}
              role="option"
              aria-selected={f.id === selectedId}
              className={`absolute left-0 flex w-full cursor-default items-center gap-3 border-b border-line/60 px-3 ${
                f.id === selectedId
                  ? "bg-select group-focus:bg-select-focus group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)]"
                  : "hover:bg-hover"
              }`}
              style={{ top: v.start, height: rowHeight }}
              onMouseDown={() => {
                onSelect(f.id);
              }}
              onContextMenu={(e) => {
                onContextMenu(e, f.id);
              }}
            >
              {f.id === selectedId && (
                <span aria-hidden className="absolute top-2 bottom-2 left-0.5 w-[3px] rounded-full bg-accent" />
              )}
              <span className="tabular w-7 shrink-0 text-right text-[12px] text-fg-subtle">{v.index + 1}</span>
              <File className="size-4 shrink-0 text-fg-subtle" strokeWidth={1.75} />
              <div className="min-w-0 flex-1">
                <div className="truncate" title={f.name}>
                  <bdi>{f.name}</bdi>
                </div>
                <div className="truncate text-[12px] text-fg-subtle" title={f.dir}>
                  <bdi>{dir || "."}</bdi>
                </div>
              </div>
              <div className="hidden w-28 shrink-0 lg:block">
                <div className="h-1.5 overflow-hidden rounded-full bg-track">
                  <div
                    className="h-full rounded-full bg-bar"
                    style={{ width: `${largest ? (size / largest) * 100 : 0}%` }}
                  />
                </div>
              </div>
              <span className="tabular w-20 shrink-0 text-right font-medium">{formatBytes(size)}</span>
              <span className="tabular w-24 shrink-0 text-right text-fg-muted">{formatDate(f.mtime)}</span>
            </div>
          );
        })}
      </div>
    </div>
  );
}
