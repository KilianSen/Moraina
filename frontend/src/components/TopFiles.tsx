import { useRef } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { File } from "lucide-react";
import { type FileItem, type Mode, sizeOf } from "../lib/api";
import { formatBytes, formatDate } from "../lib/format";

const ROW_HEIGHT = 40;

interface Props {
  files: FileItem[] | undefined;
  mode: Mode;
  rootPath: string;
  selectedId: number;
  onSelect: (id: number) => void;
  onContextMenu: (e: React.MouseEvent, id: number) => void;
  /** Delete (Cmd+Backspace on macOS) on the selected file. */
  onTrash: (id: number) => void;
}

export function TopFiles({ files, mode, rootPath, selectedId, onSelect, onContextMenu, onTrash }: Props) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const list = files ?? [];
  const virtualizer = useVirtualizer({
    count: list.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: 10,
  });
  const largest = list[0] ? sizeOf(list[0], mode) : 0;

  if (files?.length === 0) {
    return <div className="flex h-full items-center justify-center text-zinc-500">No files here.</div>;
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
              className={`absolute left-0 flex w-full cursor-default items-center gap-3 px-3 ${
                f.id === selectedId
                  ? "bg-sky-500/15 group-focus:bg-sky-500/25 group-focus-visible:shadow-[inset_0_0_0_1px_var(--color-sky-500)] dark:bg-sky-400/15 dark:group-focus:bg-sky-400/25"
                  : "hover:bg-zinc-200/50 dark:hover:bg-zinc-800/60"
              }`}
              style={{ top: v.start, height: ROW_HEIGHT }}
              onMouseDown={() => {
                onSelect(f.id);
              }}
              onContextMenu={(e) => {
                onContextMenu(e, f.id);
              }}
            >
              <span className="tabular w-8 shrink-0 text-right text-[11px] text-zinc-500">{v.index + 1}</span>
              <File className="size-4 shrink-0 text-zinc-400" strokeWidth={1.75} />
              <div className="min-w-0 flex-1">
                <div className="truncate" title={f.name}>
                  <bdi>{f.name}</bdi>
                </div>
                <div className="truncate text-[11px] text-zinc-600 dark:text-zinc-400" title={f.dir}>
                  <bdi>{dir || "."}</bdi>
                </div>
              </div>
              <div className="hidden w-28 shrink-0 lg:block">
                <div className="h-1.5 overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-800">
                  <div
                    className="h-full rounded-full bg-sky-500"
                    style={{ width: `${largest ? (size / largest) * 100 : 0}%` }}
                  />
                </div>
              </div>
              <span className="tabular w-20 shrink-0 text-right font-medium">{formatBytes(size)}</span>
              <span className="tabular w-24 shrink-0 text-right text-zinc-600 dark:text-zinc-400">
                {formatDate(f.mtime)}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}
