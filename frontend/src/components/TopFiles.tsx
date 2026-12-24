import { useEffect, useId, useMemo, useRef } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { File, FileSearch } from "lucide-react";
import { type FileItem, type Mode, sizeOf } from "../lib/api";
import { formatBytes, formatDate, middleEllipsis } from "../lib/format";
import { type Selection, arrowTo, handleSelectionKey, modsOf } from "../lib/selection";
import { EmptyState } from "./EmptyState";
import { Name } from "./Name";
import { displayName } from "../lib/display";

/** Row heights for the comfortable and compact densities (Settings > Display). */
const ROW_HEIGHT = 42;
const ROW_HEIGHT_COMPACT = 34;

interface Props {
  files: FileItem[] | undefined;
  mode: Mode;
  rootPath: string;
  /** The selection; its cursor is the item the keyboard is on. */
  sel: Selection;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** Delete (Cmd+Backspace on macOS) on the selected file. */
  onTrash: (id: number) => void;
  /** Compact rows (Settings > Display > Row density). */
  dense?: boolean;
}

export function TopFiles({ files, mode, rootPath, sel, onSelect, onContextMenu, onTrash, dense = false }: Props) {
  const selectedId = sel.cursor;
  const uid = useId();
  const scrollRef = useRef<HTMLDivElement>(null);
  const list = files ?? [];
  // The files in order, for range selection: once per list, not per render.
  const order = useMemo(() => (files ?? []).map((f) => f.id), [files]);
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
  const select = (index: number, key?: React.KeyboardEvent) => {
    const i = Math.max(0, Math.min(list.length - 1, index));
    const f = list[i];
    if (f) {
      if (!key || !arrowTo(key, sel, order, f.id)) {
        onSelect(f.id);
      }
      virtualizer.scrollToIndex(i, { align: "auto" });
    }
  };
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (handleSelectionKey(e, sel, order, selectedIndex >= 0 ? selectedId : undefined)) {
      return;
    }
    switch (e.key) {
      case "ArrowDown":
        select(selectedIndex + 1, e);
        break;
      case "ArrowUp":
        select(selectedIndex < 0 ? 0 : selectedIndex - 1, e);
        break;
      case "PageDown":
        select(selectedIndex + 10, e);
        break;
      case "PageUp":
        select(selectedIndex - 10, e);
        break;
      case "Home":
        select(0, e);
        break;
      case "End":
        select(list.length - 1, e);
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
    <div className="flex h-full flex-col">
      <div className="flex h-7 shrink-0 items-center gap-3 border-b border-line/60 px-3 text-[11px] font-medium text-fg-subtle">
        <span className="w-7 shrink-0 text-right">#</span>
        <span className="min-w-0 flex-1 pl-7">File</span>
        <span className="hidden w-28 shrink-0 text-right lg:block">Relative</span>
        <span className="w-20 shrink-0 text-right">{mode === "alloc" ? "On disk" : "Size"}</span>
        <span className="w-24 shrink-0 text-right">Modified</span>
      </div>
      <div
        ref={scrollRef}
        tabIndex={0}
        role="listbox"
        aria-label="Largest files"
        aria-multiselectable="true"
        aria-activedescendant={selected ? `${uid}file-${selected.id}` : undefined}
        onKeyDown={onKeyDown}
        className="group min-h-0 flex-1 overflow-auto outline-none"
      >
        <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((v) => {
            const f = list[v.index];
            if (!f) {
              return null;
            }
            const size = sizeOf(f, mode);
            const dir = f.dir.startsWith(rootPath) ? f.dir.slice(rootPath.length).replace(/^[\\/]/, "") : f.dir;
            const selected = sel.ids.has(f.id);
            const relPct = largest ? Math.round((size / largest) * 100) : 0;
            return (
              <div
                key={f.id}
                id={`${uid}file-${f.id}`}
                role="option"
                aria-selected={selected}
                className={`absolute inset-x-1.5 flex cursor-default items-center gap-3 rounded-md border-b border-line/30 px-2.5 transition-colors ${
                  selected ? "bg-select group-focus:bg-select-focus" : "hover:bg-hover"
                } ${f.id === selectedId ? "group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-accent)]" : ""}`}
                style={{ top: v.start, height: rowHeight }}
                onMouseDown={(e) => {
                  if (e.button === 2 && selected) {
                    return; // right-click on the selection: the menu acts on all of it
                  }
                  const mods = modsOf(e);
                  if (mods.toggle || mods.range) {
                    e.preventDefault();
                    scrollRef.current?.focus();
                    sel.click(order, f.id, mods);
                  } else {
                    onSelect(f.id);
                  }
                }}
                onContextMenu={(e) => {
                  onContextMenu(e, f.id);
                }}
              >
                <span className="tabular w-7 shrink-0 text-right text-[12px] text-fg-subtle">{v.index + 1}</span>
                <File className="size-4 shrink-0 text-fg-subtle" strokeWidth={1.75} />
                <div className="min-w-0 flex-1">
                  <div className="truncate" title={displayName(f.name)}>
                    <Name text={f.name} />
                  </div>
                  <div className="truncate text-[12px] text-fg-subtle" title={displayName(f.dir)}>
                    <Name text={middleEllipsis(dir || ".", 72)} />
                  </div>
                </div>
                <div
                  className="hidden w-28 shrink-0 lg:block"
                  title={`${formatBytes(size)} — ${relPct}% of largest file`}
                >
                  <div className="h-1 overflow-hidden rounded-full bg-track">
                    <div
                      className="h-full rounded-full bg-bar"
                      style={{ width: `${largest ? (size / largest) * 100 : 0}%` }}
                    />
                  </div>
                </div>
                <span className="tabular w-20 shrink-0 text-right font-medium">
                  {/* The row is read as one line: say what each number is. */}
                  <span className="sr-only">{mode === "alloc" ? ", on disk " : ", size "}</span>
                  {formatBytes(size)}
                </span>
                <span className="tabular w-24 shrink-0 text-right text-fg-subtle">
                  {f.mtime > 0 && <span className="sr-only">, modified </span>}
                  {formatDate(f.mtime)}
                </span>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
