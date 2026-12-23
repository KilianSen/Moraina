import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Clipboard, ExternalLink, FolderSearch, Trash2, TriangleAlert } from "lucide-react";
import { Disk, type Item, type Mode, sizeOf } from "./api";
import type { TrashCandidate } from "../../bindings/diskvis/models";
import { formatBytes, formatCount } from "./format";
import { ConfirmDialog, ContextMenu, type MenuItem } from "../components/ContextMenu";
import { Name } from "../components/Name";
import { displayName } from "./display";
import { trashName, revealLabel } from "./platform";
import { errorText } from "./errors";

const ROOT_BLOCKED = `The scanned folder itself cannot be moved to the ${trashName}.`;
const SCAN_BLOCKED = `Wait for the scan to finish before moving items to the ${trashName}.`;
const STALE = "The folder was rescanned since this was shown; try again.";
/** Why a saved scan made on another computer offers only copying paths. */
export const REMOTE = "This saved scan was made on another computer: its files are not here.";

/** How many items the confirmation lists by name. */
const LISTED = 6;

/** path below root, as "./a/b"; the full path if it is not below it. */
function relativePath(path: string, root: string): string {
  const base = root.replace(/[\\/]+$/, "");
  const rest = path.slice(base.length);
  if (base && path.startsWith(base) && /^[\\/]/.test(rest)) {
    return `.${rest}`;
  }
  return path;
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
  const [confirm, setConfirm] = useState<{ generation: number; candidates: TrashCandidate[] } | null>(null);
  const [busy, setBusy] = useState(false);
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
    (confirm: { generation: number; candidates: TrashCandidate[] }) => {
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
          if (ok.size > 0) {
            onTrashed(chosen.filter((i) => ok.has(i.id)));
          }
          const first = failed[0];
          if (first) {
            const name = chosen.find((i) => i.id === first.id)?.name ?? "";
            onError(
              failed.length === 1
                ? `Could not move “${name}” to the ${trashName}: ${first.error ?? ""}`
                : `Could not move ${failed.length} of ${chosen.length} chosen to the ${trashName}. “${name}”: ${first.error ?? ""}`,
            );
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
    [onError, onTrashed],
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
          if (first) {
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
            moveToTrash({ generation, candidates }); // lets go of `held` when done
          } else if (candidates.length > 0) {
            setConfirm({ generation, candidates }); // closing it lets go of `held`
          } else {
            held.current = false;
          }
        })
        .catch((e: unknown) => {
          held.current = false;
          if (current()) {
            onError(errorText(e));
          }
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
  const unscanned = confirm?.candidates.some((c) => c.unscanned) ?? false;
  const unreadable = confirm?.candidates.some((c) => c.unreadable) ?? false;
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
            <ul className="max-h-48 divide-y divide-line overflow-auto rounded-md border border-line bg-sunken">
              {/* Each item's path, not just its name: a name can look like another
                  (spaces, lookalike letters), its folder tells them apart. */}
              {confirm.candidates.slice(0, LISTED).map((c) => (
                <li key={c.item.id} className="flex min-h-7 items-center justify-between gap-3 px-2.5 py-1">
                  <span className="min-w-0 font-mono text-[12px] break-all text-fg" title={displayName(c.path)}>
                    <Name text={relativePath(c.path, rootPath)} />
                  </span>
                  <span className="tabular shrink-0 text-fg-muted">{formatBytes(sizeOf(c.item, mode))}</span>
                </li>
              ))}
              {items.length > LISTED && (
                <li className="flex h-7 items-center px-2.5 text-fg-subtle">
                  and {formatCount(items.length - LISTED)} more
                </li>
              )}
            </ul>
          )}
          {(unscanned || unreadable) && (
            <div
              role="alert"
              className="mt-3 flex gap-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-warn-text"
            >
              <TriangleAlert className="mt-0.5 size-4 shrink-0" strokeWidth={1.75} />
              <span>
                <strong className="font-semibold">Size unknown</strong> —{" "}
                {unscanned && unreadable
                  ? "the scan was stopped, and some folders could not be read"
                  : unscanned
                    ? "the scan was stopped before all of it was read"
                    : "some folders in it could not be read"}
                . It may hold much more than shown.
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
            {(unscanned || unreadable) && "At least "}
            <span className="tabular font-semibold text-fg">{formatBytes(total)}</span>
            {items.some((i) => i.isDir) &&
              ` in ${formatCount(items.reduce((n, i) => n + (i.isDir ? i.files : 1), 0))} files`}
            . You can restore {items.length === 1 ? "it" : "them"} from the {trashName}.
          </p>
        </ConfirmDialog>
      )}
    </>
  );

  return { openMenu, trash, copyPaths, reveal, element };
}
