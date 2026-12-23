import { useCallback, useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { ArrowUp, ChartPie, ChevronRight, Files, LayoutGrid, Sparkles } from "lucide-react";
import {
  Disk,
  type Item,
  type Mode,
  type Progress,
  type Rule,
  type ScanInfo,
  ScanProgress,
  type Volume,
  sizeOf,
} from "./lib/api";
import { formatBytes, formatCount } from "./lib/format";
import { useLive, useStored } from "./lib/hooks";
import { useFileActions } from "./lib/fileActions";
import { ProgressLine, StatusBar, Toolbar, Welcome } from "./components/Chrome";
import { TreeView } from "./components/TreeView";
import { Treemap } from "./components/Treemap";
import { TopFiles } from "./components/TopFiles";
import { FileTypes } from "./components/FileTypes";
import { Cleanup } from "./components/Cleanup";

type Tab = "map" | "files" | "types" | "cleanup";

const TABS: { id: Tab; label: string; icon: typeof LayoutGrid }[] = [
  { id: "map", label: "Treemap", icon: LayoutGrid },
  { id: "files", label: "Largest files", icon: Files },
  { id: "types", label: "File types", icon: ChartPie },
  { id: "cleanup", label: "Cleanup", icon: Sparkles },
];

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

export default function App() {
  const [volumes, setVolumes] = useState<Volume[]>([]);
  const [scan, setScan] = useState<ScanInfo | null>(null);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [tick, setTick] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [mode, setMode] = useStored<Mode>("diskvis.mode", "size");
  const [tab, setTab] = useStored<Tab>("diskvis.tab", "map");

  const [expanded, setExpanded] = useState<Set<number>>(() => new Set());
  // selectedId: highlighted in the tree and treemap. focusId: the directory
  // the right-hand panel shows.
  const [selectedId, setSelectedId] = useState(0);
  const [focusId, setFocusId] = useState(0);
  const [scrollRequest, setScrollRequest] = useState(0);
  const [leftWidth, setLeftWidth] = useState(() => Math.round(window.innerWidth * 0.5));

  const generation = useRef(0);
  const scanning = !!scan && !progress?.done;

  const refreshVolumes = useCallback(() => {
    Disk.Volumes()
      .then((v) => {
        setVolumes(v ?? []);
      })
      .catch(console.error);
  }, []);
  useEffect(refreshVolumes, [refreshVolumes]);

  // The cleanup rules never change while the app runs; tree rows refer to
  // them by tag.
  const [rules, setRules] = useState<Rule[]>([]);
  useEffect(() => {
    Disk.Rules()
      .then((r) => {
        setRules(r ?? []);
      })
      .catch(console.error);
  }, []);

  useEffect(
    () =>
      Events.On(ScanProgress, (ev) => {
        const p = ev.data;
        if (p.generation !== generation.current) {
          return;
        }
        setProgress(p);
        setTick((t) => t + 1);
      }),
    [],
  );

  const startScan = useCallback((path: string) => {
    setError(null);
    Disk.StartScan(path)
      .then((info) => {
        generation.current = info.generation;
        setScan(info);
        setProgress(null);
        setExpanded(new Set([info.rootId]));
        setSelectedId(info.rootId);
        setFocusId(info.rootId);
      })
      .catch((e: unknown) => {
        setError(errorText(e));
      });
  }, []);

  const pickFolder = useCallback(() => {
    Disk.PickFolder()
      .then((path) => {
        if (path) {
          startScan(path);
        }
      })
      .catch((e: unknown) => {
        setError(errorText(e));
      });
  }, [startScan]);

  const gen = scan?.generation ?? 0;
  const rows = useLive(
    () => (scan ? Disk.Rows([...expanded], mode).then((r) => r ?? []) : null),
    [gen, expanded, mode],
    tick,
    400,
  );
  const focus = useLive(() => (scan ? Disk.Node(focusId) : null), [gen, focusId], tick, 500);
  const crumbs = useLive(() => (scan ? Disk.Breadcrumbs(focusId).then((c) => c ?? []) : null), [gen, focusId], 0, 0);
  const treemapData = useLive(
    () => (scan && tab === "map" ? Disk.Treemap(focusId, mode).then((t) => t ?? undefined) : null),
    [gen, focusId, mode, tab],
    tick,
    1500,
  );
  const topFiles = useLive(
    () => (scan && tab === "files" ? Disk.TopFiles(focusId, 1000, mode).then((f) => f ?? []) : null),
    [gen, focusId, mode, tab],
    tick,
    2000,
  );
  const fileTypes = useLive(
    () => (scan && tab === "types" ? Disk.Extensions(focusId, mode).then((e) => e ?? []) : null),
    [gen, focusId, mode, tab],
    tick,
    2000,
  );
  const cleanup = useLive(
    () => (scan && tab === "cleanup" ? Disk.Cleanup(focusId, mode).then((g) => g ?? []) : null),
    [gen, focusId, mode, tab],
    tick,
    2000,
  );

  const toggle = useCallback((item: Item) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(item.id)) {
        next.delete(item.id);
      } else {
        next.add(item.id);
      }
      return next;
    });
  }, []);

  const selectRow = useCallback((item: Item) => {
    setSelectedId(item.id);
    setFocusId(item.isDir ? item.id : item.parent);
  }, []);

  /** Selects a node anywhere in the tree, expanding and scrolling to it. */
  const reveal = useCallback((id: number) => {
    setSelectedId(id);
    Disk.Ancestors(id)
      .then((list) => {
        const ancestors = list ?? [];
        setExpanded((prev) => (ancestors.every((a) => prev.has(a)) ? prev : new Set([...prev, ...ancestors])));
        setScrollRequest((n) => n + 1);
      })
      .catch((e: unknown) => {
        console.error(e);
      });
  }, []);

  const openDir = useCallback(
    (id: number) => {
      setFocusId(id);
      reveal(id);
    },
    [reveal],
  );

  // After items were moved to the trash: refresh the views, select what held
  // them, and leave the focused folder if it went too.
  const onTrashed = useCallback(
    (items: Item[]) => {
      const ids = new Set(items.map((i) => i.id));
      const top = items.find((i) => !ids.has(i.parent)) ?? items[0];
      if (!top) {
        return;
      }
      setError(null);
      setTick((t) => t + 1);
      setSelectedId(top.parent);
      Disk.Node(focusId).catch(() => {
        setFocusId(top.parent);
      });
    },
    [focusId],
  );
  const fileActions = useFileActions({
    generation: gen,
    rootId: scan?.rootId ?? 0,
    scanning,
    mode,
    onTrashed,
    onError: setError,
  });
  /** Moves nodes to the trash after asking for confirmation. */
  const trash = fileActions.trash;

  const startResize = (e: React.MouseEvent) => {
    e.preventDefault();
    const startX = e.clientX;
    const startWidth = leftWidth;
    const onMove = (ev: MouseEvent) => {
      setLeftWidth(Math.max(420, Math.min(window.innerWidth - 360, startWidth + ev.clientX - startX)));
    };
    const onUp = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      document.body.style.cursor = "";
    };
    document.body.style.cursor = "col-resize";
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  const parentCrumb = crumbs && crumbs.length > 1 ? crumbs[crumbs.length - 2] : null;

  return (
    <div className="flex h-full flex-col">
      <Toolbar
        volumes={volumes}
        rootPath={scan?.rootPath ?? null}
        scanning={scanning}
        mode={mode}
        onMode={setMode}
        onRefreshVolumes={refreshVolumes}
        onScan={startScan}
        onPickFolder={pickFolder}
        onStop={() => {
          void Disk.CancelScan();
        }}
      />
      <ProgressLine active={scanning} />

      {!scan ? (
        <div className="min-h-0 flex-1">
          <Welcome volumes={volumes} onScan={startScan} onRefresh={refreshVolumes} onPickFolder={pickFolder} />
        </div>
      ) : (
        <div className="flex min-h-0 flex-1">
          <section className="min-w-0 shrink-0 bg-white dark:bg-zinc-900" style={{ width: leftWidth }}>
            <TreeView
              rows={rows ?? []}
              rules={rules}
              mode={mode}
              selectedId={selectedId}
              scrollRequest={scrollRequest}
              onSelect={selectRow}
              onToggle={toggle}
              onContextMenu={(e, item) => {
                fileActions.openMenu(e, item.id);
              }}
              onTrash={(item) => {
                trash([item.id]);
              }}
            />
          </section>
          <div
            className="w-1 shrink-0 cursor-col-resize border-l border-zinc-200 bg-zinc-50 hover:bg-sky-500/40 dark:border-zinc-800 dark:bg-zinc-900"
            onMouseDown={startResize}
          />
          <section className="flex min-w-0 flex-1 flex-col bg-zinc-50 dark:bg-zinc-950/40">
            {/* Where the panel is, and how big it is. */}
            <div className="flex shrink-0 items-center gap-2 border-b border-zinc-200 px-3 py-2 dark:border-zinc-800">
              <button
                className="flex size-6 items-center justify-center rounded text-zinc-500 hover:bg-zinc-200 disabled:opacity-30 dark:hover:bg-zinc-800"
                disabled={!parentCrumb}
                title="Up one level"
                onClick={() => {
                  if (parentCrumb) {
                    openDir(parentCrumb.id);
                  }
                }}
              >
                <ArrowUp className="size-4" />
              </button>
              <nav className="flex min-w-0 flex-1 items-center overflow-hidden text-[12px]">
                {(crumbs ?? []).map((c, i, all) => (
                  <span key={c.id} className={`flex items-center ${i === all.length - 1 ? "min-w-0" : "shrink-0"}`}>
                    {i > 0 && <ChevronRight className="mx-0.5 size-3 shrink-0 text-zinc-400" />}
                    <button
                      className={`truncate rounded px-1 py-0.5 hover:bg-zinc-200 dark:hover:bg-zinc-800 ${
                        i === all.length - 1
                          ? "font-semibold text-zinc-900 dark:text-white"
                          : "max-w-40 text-zinc-500 dark:text-zinc-400"
                      }`}
                      onClick={() => {
                        openDir(c.id);
                      }}
                      title={c.name}
                    >
                      {c.name}
                    </button>
                  </span>
                ))}
              </nav>
              {focus && (
                <div className="tabular shrink-0 text-right text-[12px] text-zinc-500 dark:text-zinc-400">
                  <span className="font-semibold text-zinc-900 dark:text-white">
                    {formatBytes(sizeOf(focus, mode))}
                  </span>{" "}
                  · {formatCount(focus.files)} files · {formatCount(focus.dirs)} folders
                </div>
              )}
            </div>
            <div className="flex shrink-0 gap-1 border-b border-zinc-200 px-2 dark:border-zinc-800">
              {TABS.map(({ id, label, icon: Icon }) => (
                <button
                  key={id}
                  onClick={() => {
                    setTab(id);
                  }}
                  className={`-mb-px flex items-center gap-1.5 border-b-2 px-3 py-2 font-medium transition-colors ${
                    tab === id
                      ? "border-sky-500 text-zinc-900 dark:text-white"
                      : "border-transparent text-zinc-500 hover:text-zinc-800 dark:text-zinc-400 dark:hover:text-zinc-200"
                  }`}
                >
                  <Icon className="size-4" /> {label}
                </button>
              ))}
            </div>
            <div className="min-h-0 flex-1">
              {tab === "map" && (
                <Treemap
                  data={treemapData}
                  selectedId={selectedId}
                  onSelect={reveal}
                  onOpen={openDir}
                  onContextMenu={fileActions.openMenu}
                />
              )}
              {tab === "files" && (
                <TopFiles
                  files={topFiles}
                  mode={mode}
                  rootPath={scan.rootPath}
                  selectedId={selectedId}
                  onSelect={reveal}
                  onContextMenu={fileActions.openMenu}
                />
              )}
              {tab === "types" && <FileTypes stats={fileTypes} mode={mode} />}
              {tab === "cleanup" && (
                <Cleanup
                  groups={cleanup}
                  mode={mode}
                  rootPath={scan.rootPath}
                  selectedId={selectedId}
                  onSelect={reveal}
                />
              )}
            </div>
          </section>
        </div>
      )}
      <StatusBar progress={scan ? progress : null} mode={mode} error={error} />
      {fileActions.element}
    </div>
  );
}
