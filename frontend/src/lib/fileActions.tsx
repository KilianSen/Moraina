import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Clipboard, ExternalLink, FolderSearch, Trash2, TriangleAlert } from "lucide-react";
import { Disk, type Item, type Mode, sizeOf } from "./api";
import type { TrashCandidate } from "../../bindings/moraina/internal/app/models";
import { formatBytes, formatCount } from "./format";
import { ConfirmDialog, ContextMenu, NoticeDialog, type MenuItem } from "../components/ContextMenu";
import { Toast } from "../components/Toast";
import { PathList } from "../components/PathList";
import { Name } from "../components/Name";
import { displayName } from "./display";
import { trashName, revealLabel } from "./platform";
import { errorText } from "./errors";

const ROOT_BLOCKED = `The scanned folder itself cannot be moved to the ${trashName}.`;
const SCAN_BLOCKED = `Wait for the scan to finish before moving items to the ${trashName}.`;
const STALE = "The folder was rescanned since this was shown; try again.";
/** Why a saved scan made on another computer offers only copying paths. */
export const REMOTE = "This saved scan was made on another computer: its files are not here.";

/** A confirmation to move items to the trash, for the scan of generation. */
interface Pending {
  generation: number;
  candidates: TrashCandidate[];
  /** What was asked for but cannot be moved, and why: listed, left out. */
  refused: TrashCandidate[];
}

/** What could not be moved to the trash, and why. */
interface Failures {
  generation: number;
  /** How many of the chosen were moved. */
  moved: number;
  items: { id: number; path: string; reason: string }[];
}

/** "Moved 12 items (1.4 GiB) to the Recycle Bin". */
export function movedText(items: Item[], mode: Mode): string {
  const size = formatBytes(items.reduce((sum, i) => sum + sizeOf(i, mode), 0));
  const what = items.length === 1 ? `“${displayName(items[0]?.name ?? "")}”` : `${formatCount(items.length)} items`;
  return `Moved ${what} (${size}) to the ${trashName}`;
}

/**
 * Why part of the chosen items' contents is not counted, one phrase per
 * reason the backend named ("the scan was stopped before all of it was
 * read"): folders skipped on purpose (cloud-only, excluded) are not blamed
 * on a stopped scan.
 */
export function notCountedReasons(
  candidates: Pick<TrashCandidate, "unscanned" | "unreadable" | "denied" | "cloud" | "excluded">[],
): string[] {
  const any = (f: (c: (typeof candidates)[number]) => boolean) => candidates.some(f);
  const out: string[] = [];
  if (any((c) => c.unscanned)) {
    out.push("the scan was stopped before all of it was read");
  }
  if (any((c) => c.cloud)) {
    out.push("folders kept only in the cloud were not read, so as not to download them");
  }
  if (any((c) => c.excluded)) {
    out.push("folders excluded from scans (Settings) were not read");
  }
  if (any((c) => c.unreadable)) {
    out.push(
      any((c) => c.denied) ? "some folders could not be read (access denied)" : "some folders could not be read",
    );
  }
  return out;
}

/** "a, b and c". */
function joinReasons(reasons: string[]): string {
  if (reasons.length < 2) {
    return reasons[0] ?? "";
  }
  return `${reasons.slice(0, -1).join(", ")} and ${reasons[reasons.length - 1] ?? ""}`;
}

interface Options {
  /**
   * Ask before moving a single file (Settings > File actions). Folders and
   * several items are always confirmed.
   */
  confirmSingleFile: boolean;
  /** The scan generation the node IDs belong to; the backend refuses IDs of another one. */
  generation: number;
  rootId: number;
  /** The scanned folder: the confirmation lists paths relative to it. */
  rootPath: string;
  scanning: boolean;
  /**
   * Whether the view is in the front. A view in the background opens no
   * confirmation (it would cover the tab shown) and moves nothing.
   */
  active?: boolean;
  /** A saved scan made on another computer: only copying paths works. */
  remote?: boolean;
  /** Why nothing can be moved to the trash in this window at all, if so. */
  trashOff?: string;
  mode: Mode;
  /** Called with the items that were moved to the trash. */
  onTrashed: (items: Item[]) => void;
  onError: (message: string) => void;
}

/** What else a context menu shows besides the node's own items. */
export interface MenuMore {
  /** The selection the node is part of: the menu acts on all of it. */
  ids?: number[];
  /** Items added at the end of the menu. */
  extra?: MenuItem[];
}

export interface FileActions {
  /**
   * Opens the context menu for a node at the mouse position. With
   * `more.ids` (the selection the node is part of), the menu acts on all of
   * them; `more.extra` items go at its end.
   */
  openMenu: (e: React.MouseEvent, id: number, more?: MenuMore) => void;
  /** Asks for confirmation, then moves the nodes to the trash. */
  trash: (ids: number[]) => void;
  /** Puts the nodes' paths on the clipboard, one per line. */
  copyPaths: (ids: number[]) => void;
  /** Shows the node in Explorer, Finder or the file manager. */
  reveal: (id: number) => void;
  /** Opens the node with its app (Ctrl+O); not for a saved scan of another computer. */
  open: (id: number) => void;
  /** True while the backend prepares a confirmation: a busy state, not a second request. */
  preparing: boolean;
  /** The menu and dialog, to render once. */
  element: ReactNode;
}

/** The right-click menu and the move-to-trash flow, shared by all views. */
export function useFileActions({
  confirmSingleFile,
  generation,
  rootId,
  rootPath,
  scanning,
  active = true,
  remote = false,
  trashOff,
  mode,
  onTrashed,
  onError,
}: Options): FileActions {
  // Both remember the generation their IDs came from: IDs are reused by every scan.
  const [menu, setMenu] = useState<{
    x: number;
    y: number;
    id: number;
    ids: number[];
    generation: number;
    extra?: MenuItem[];
  } | null>(null);
  const [confirm, setConfirm] = useState<Pending | null>(null);
  const [busy, setBusy] = useState(false);
  // While the backend prepares the confirmation (Disk.Selection, PrepareTrash).
  const [preparing, setPreparing] = useState(false);
  // What could not be moved, after a move: listed in full, to copy.
  const [failures, setFailures] = useState<Failures | null>(null);
  // What was moved: a short note that goes by itself; seq tells two notes
  // of the same text apart, so the second stays as long.
  const [moved, setMoved] = useState<{ text: string; seq: number } | null>(null);
  // What the answers of the backend are checked against when they arrive:
  // the generation and whether the view is still in the front by then.
  const now = useRef({ generation, active });
  useEffect(() => {
    now.current = { generation, active };
  }, [generation, active]);
  // Held from Delete until its confirmation closes or the move finished:
  // pressing Delete again meanwhile (also while the backend still prepares
  // the confirmation) must neither move the items twice nor replace the
  // confirmation the first press opens. A ref, not state: the second press
  // can come before the first one's state is drawn.
  const held = useRef(false);
  // True while Disk.Trash runs, before `busy` is drawn.
  const moving = useRef(false);

  const closeMenu = useCallback(() => {
    setMenu(null);
  }, []);

  const openMenu = useCallback(
    (e: React.MouseEvent, id: number, more?: MenuMore) => {
      e.preventDefault();
      const ids = more?.ids;
      setMenu({
        x: e.clientX,
        y: e.clientY,
        id,
        ids: ids && ids.length > 1 ? ids : [id],
        generation,
        extra: more?.extra,
      });
    },
    [generation],
  );

  /** Moves the candidates to the trash: after the confirmation, or for a single file without one. */
  const moveToTrash = useCallback(
    (confirm: Pending) => {
      if (confirm.generation !== now.current.generation) {
        held.current = false;
        setConfirm(null);
        onError(STALE);
        return;
      }
      if (moving.current) {
        return;
      }
      moving.current = true;
      const chosen = confirm.candidates.map((c) => c.item);
      setBusy(true);
      Disk.Trash(
        confirm.generation,
        chosen.map((i) => i.id),
      )
        .then((results) => {
          const ok = new Set((results ?? []).filter((r) => r.ok).map((r) => r.id));
          const failed = (results ?? []).filter((r) => !r.ok);
          const gone = chosen.filter((i) => ok.has(i.id));
          if (gone.length > 0) {
            onTrashed(gone);
            setMoved((prev) => ({ text: movedText(gone, mode), seq: (prev?.seq ?? 0) + 1 }));
          }
          if (failed.length > 0) {
            const paths = new Map(confirm.candidates.map((c) => [c.item.id, c.path]));
            setFailures({
              generation: confirm.generation,
              moved: gone.length,
              items: failed.map((r) => ({ id: r.id, path: paths.get(r.id) ?? "", reason: r.error ?? "" })),
            });
          }
        })
        .catch((e: unknown) => {
          onError(errorText(e));
        })
        .finally(() => {
          moving.current = false;
          held.current = false;
          setBusy(false);
          setConfirm(null);
        });
    },
    [onError, onTrashed, mode],
  );

  const trash = useCallback(
    (ids: number[]) => {
      if (held.current) {
        // A confirmation is open or on its way: never replace it behind the
        // user's back, nor move the same items twice.
        return;
      }
      const wanted = ids.filter((id) => id !== rootId);
      if (trashOff) {
        onError(trashOff);
        return;
      }
      if (remote) {
        onError(REMOTE);
        return;
      }
      if (wanted.length === 0) {
        onError(ROOT_BLOCKED);
        return;
      }
      if (scanning) {
        onError(SCAN_BLOCKED);
        return;
      }
      held.current = true;
      setPreparing(true);
      /** Whether what was asked is still what the user sees. */
      const current = () => now.current.generation === generation && now.current.active;
      // Items inside other chosen items go with them: leave them out, so
      // that neither the list nor the total counts them twice.
      const top =
        wanted.length > 1
          ? Disk.Selection(generation, wanted).then((info) => (info.topIds ?? []).filter((id) => id !== rootId))
          : Promise.resolve(wanted);
      top
        .then((ids) => Disk.PrepareTrash(generation, ids))
        .then((all) => {
          if (!current()) {
            held.current = false;
            return; // rescanned, or another tab came to the front meanwhile
          }
          const candidates = (all ?? []).filter((c) => !c.refused);
          const refused = (all ?? []).filter((c) => c.refused);
          const first = refused[0];
          if (first && candidates.length === 0) {
            // Nothing to confirm: say why here. Otherwise the confirmation
            // lists what it leaves out, where it is seen.
            onError(
              refused.length === 1
                ? `“${first.item.name}” cannot be moved to the ${trashName}: ${first.refused ?? ""}`
                : `${refused.length} items cannot be moved to the ${trashName}. “${first.item.name}”: ${first.refused ?? ""}`,
            );
          }
          const only = candidates.length === 1 ? candidates[0] : undefined;
          if (only && !only.item.isDir && !only.snapshot && !confirmSingleFile && refused.length === 0) {
            // A single file, and the user chose not to be asked for one. A
            // file of a saved scan is still confirmed: the dialog warns that
            // it may have changed since.
            moveToTrash({ generation, candidates, refused }); // lets go of `held` when done
          } else if (candidates.length > 0) {
            setConfirm({ generation, candidates, refused }); // closing it lets go of `held`
          } else {
            held.current = false;
          }
        })
        .catch((e: unknown) => {
          held.current = false;
          if (current()) {
            onError(errorText(e));
          }
        })
        .finally(() => {
          setPreparing(false);
        });
    },
    [generation, rootId, scanning, remote, trashOff, onError, confirmSingleFile, moveToTrash],
  );

  const report = (p: Promise<void>) => {
    p.catch((e: unknown) => {
      onError(errorText(e));
    });
  };

  const doTrash = () => {
    if (confirm) {
      moveToTrash(confirm);
    }
  };

  const copyPaths = useCallback(
    (ids: number[]) => {
      Disk.CopyPaths(generation, ids).catch((e: unknown) => {
        onError(errorText(e));
      });
    },
    [generation, onError],
  );
  const reveal = useCallback(
    (id: number) => {
      Disk.Reveal(generation, id).catch((e: unknown) => {
        onError(errorText(e));
      });
    },
    [generation, onError],
  );
  const open = useCallback(
    (id: number) => {
      if (remote) {
        onError(REMOTE);
        return;
      }
      Disk.Open(generation, id).catch((e: unknown) => {
        onError(errorText(e));
      });
    },
    [generation, remote, onError],
  );

  const menuItems = (id: number, ids: number[], gen: number): MenuItem[] => {
    if (ids.length > 1) {
      const blocked = trashOff ?? (gen !== generation ? STALE : remote ? REMOTE : scanning ? SCAN_BLOCKED : undefined);
      return [
        {
          label: revealLabel,
          icon: FolderSearch,
          disabled: remote,
          hint: remote ? REMOTE : undefined,
          onSelect: () => {
            report(Disk.Reveal(gen, id));
          },
        },
        {
          label: `Copy ${formatCount(ids.length)} paths`,
          icon: Clipboard,
          onSelect: () => {
            report(Disk.CopyPaths(gen, ids));
          },
        },
        {
          label: `Move ${formatCount(ids.length)} items to ${trashName}`,
          icon: Trash2,
          danger: true,
          separatorBefore: true,
          disabled: !!blocked,
          hint: blocked,
          onSelect: () => {
            trash(ids);
          },
        },
      ];
    }
    const trashBlocked =
      trashOff ??
      (gen !== generation
        ? STALE
        : remote
          ? REMOTE
          : id === rootId
            ? ROOT_BLOCKED
            : scanning
              ? SCAN_BLOCKED
              : undefined);
    return [
      {
        label: revealLabel,
        icon: FolderSearch,
        disabled: remote,
        hint: remote ? REMOTE : undefined,
        onSelect: () => {
          report(Disk.Reveal(gen, id));
        },
      },
      {
        label: "Open",
        icon: ExternalLink,
        disabled: remote,
        hint: remote ? REMOTE : undefined,
        onSelect: () => {
          report(Disk.Open(gen, id));
        },
      },
      {
        label: "Copy path",
        icon: Clipboard,
        onSelect: () => {
          report(Disk.CopyPath(gen, id));
        },
      },
      {
        label: `Move to ${trashName}`,
        icon: Trash2,
        danger: true,
        separatorBefore: true,
        disabled: !!trashBlocked,
        hint: trashBlocked,
        onSelect: () => {
          trash([id]);
        },
      },
    ];
  };

  const items = confirm?.candidates.map((c) => c.item) ?? [];
  const total = items.reduce((sum, i) => sum + sizeOf(i, mode), 0);
  const notCounted = notCountedReasons(confirm?.candidates ?? []);
  const savedAt = confirm?.candidates.find((c) => c.snapshot)?.snapshot ?? 0;
  const path = confirm?.candidates.length === 1 ? (confirm.candidates[0]?.path ?? "") : "";
  const element = (
    <>
      {menu && (
        <ContextMenu
          x={menu.x}
          y={menu.y}
          items={[...menuItems(menu.id, menu.ids, menu.generation), ...(menu.extra ?? [])]}
          onClose={closeMenu}
        />
      )}
      {confirm && (
        <ConfirmDialog
          title={
            items.length === 1
              ? `Move “${displayName(items[0]?.name ?? "")}” to the ${trashName}?`
              : `Move ${items.length} items to the ${trashName}?`
          }
          confirmLabel={`Move to ${trashName}`}
          busy={busy}
          onConfirm={doTrash}
          onCancel={() => {
            held.current = false;
            setConfirm(null);
          }}
        >
          {path && (
            <div className="rounded-md border border-line bg-sunken px-2.5 py-1.5 font-mono text-[12px] break-all text-fg select-text">
              <Name text={path} />
            </div>
          )}
          {items.length > 1 && (
            <PathList
              label="Items to move"
              rows={confirm.candidates.map((c) => ({
                id: c.item.id,
                path: c.path,
                note: formatBytes(sizeOf(c.item, mode)),
              }))}
              rootPath={rootPath}
            />
          )}
          {confirm.refused.length > 0 && (
            <div className="mt-3 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-warn-text">
              <div className="flex gap-2">
                <TriangleAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
                <span>
                  <strong className="font-semibold">
                    {confirm.refused.length === 1
                      ? "1 item is left out"
                      : `${formatCount(confirm.refused.length)} items are left out`}
                  </strong>{" "}
                  — {confirm.refused.length === 1 ? "it" : "they"} cannot be moved to the {trashName}:
                </span>
              </div>
              <PathList
                label="Items left out"
                className="mt-2"
                rows={confirm.refused.map((c) => ({ id: c.item.id, path: c.path, reason: c.refused ?? "" }))}
                rootPath={rootPath}
              />
            </div>
          )}
          {notCounted.length > 0 && (
            <div className="mt-3 flex gap-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-warn-text">
              <TriangleAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
              <span>
                <strong className="font-semibold">Size unknown</strong> — {joinReasons(notCounted)}. It may hold much
                more than shown.
              </span>
            </div>
          )}
          {savedAt > 0 && (
            <div className="mt-3 flex gap-2 rounded-md border border-line bg-sunken px-3 py-2 text-[12px] text-fg-muted">
              <TriangleAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
              <span>
                From a saved scan of {new Date(savedAt).toLocaleString()}: a folder may hold more or less now than
                shown. Files are only moved if they are unchanged.
              </span>
            </div>
          )}
          <p className="mt-3">
            {notCounted.length > 0 && "At least "}
            <span className="tabular font-semibold text-fg">{formatBytes(total)}</span>
            {items.some((i) => i.isDir) &&
              ` in ${formatCount(items.reduce((n, i) => n + (i.isDir ? i.files : 1), 0))} files`}
            . You can restore {items.length === 1 ? "it" : "them"} from the {trashName}.
          </p>
        </ConfirmDialog>
      )}
      {failures && (
        <NoticeDialog
          title={
            failures.items.length === 1
              ? `1 item could not be moved to the ${trashName}`
              : `${formatCount(failures.items.length)} items could not be moved to the ${trashName}`
          }
          actions={[
            {
              label: "Copy paths",
              onClick: () => {
                report(
                  Disk.CopyPaths(
                    failures.generation,
                    failures.items.map((f) => f.id),
                  ),
                );
              },
            },
          ]}
          onClose={() => {
            setFailures(null);
          }}
        >
          {failures.moved > 0 && (
            <p className="mb-3">
              The other {formatCount(failures.moved)} {failures.moved === 1 ? "was" : "were"} moved.
            </p>
          )}
          <PathList
            label="Items not moved"
            rows={failures.items.map((f) => ({ id: f.id, path: f.path, reason: f.reason }))}
            rootPath={rootPath}
            open
          />
        </NoticeDialog>
      )}
      {moved && (
        <Toast
          key={moved.seq}
          message={moved.text}
          onDone={() => {
            setMoved(null);
          }}
        />
      )}
    </>
  );

  return { openMenu, trash, copyPaths, reveal, open, preparing, element };
}
