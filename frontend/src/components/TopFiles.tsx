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
}

export function TopFiles({ files, mode, rootPath, selectedId, onSelect, onContextMenu }: Props) {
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
    return <div className="flex h-full items-center justify-center text-zinc-400">No files here.</div>;
  }

  return (
    <div ref={scrollRef} className="h-full overflow-auto">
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
              className={`absolute left-0 flex w-full cursor-default items-center gap-3 px-3 ${
                f.id === selectedId
                  ? "bg-sky-500/15 dark:bg-sky-400/15"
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
              <span className="tabular w-8 shrink-0 text-right text-[11px] text-zinc-400">{v.index + 1}</span>
              <File className="size-4 shrink-0 text-zinc-400" strokeWidth={1.75} />
              <div className="min-w-0 flex-1">
                <div className="truncate" title={f.name}>
                  {f.name}
                </div>
                <div className="truncate text-[11px] text-zinc-500 dark:text-zinc-400" title={f.dir}>
                  {dir || "."}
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
              <span className="tabular w-24 shrink-0 text-right text-zinc-500 dark:text-zinc-400">
                {formatDate(f.mtime)}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}
