import { useCallback, useState, type ReactNode } from "react";
import { Clipboard, ExternalLink, FolderSearch, Trash2 } from "lucide-react";
import { Disk, type Item, type Mode, isMac, sizeOf } from "./api";
import { formatBytes, formatCount } from "./format";
import { ConfirmDialog, ContextMenu, type MenuItem } from "../components/ContextMenu";

const isWindows = navigator.userAgent.includes("Windows");
const trashName = isWindows ? "Recycle Bin" : "Trash";
const revealLabel = isMac ? "Show in Finder" : isWindows ? "Show in Explorer" : "Show in Files";

const ROOT_BLOCKED = `The scanned folder itself cannot be moved to the ${trashName}.`;
const SCAN_BLOCKED = `Wait for the scan to finish before moving items to the ${trashName}.`;

/** How many items the confirmation lists by name. */
const LISTED = 6;

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

interface Options {
  rootId: number;
  scanning: boolean;
  mode: Mode;
  /** Called with the items that were moved to the trash. */
  onTrashed: (items: Item[]) => void;
  onError: (message: string) => void;
}

export interface FileActions {
  /** Opens the context menu for a node at the mouse position. */
  openMenu: (e: React.MouseEvent, id: number) => void;
  /** Asks for confirmation, then moves the nodes to the trash. */
  trash: (ids: number[]) => void;
  /** The menu and dialog, to render once. */
  element: ReactNode;
}

/** The right-click menu and the move-to-trash flow, shared by all views. */
export function useFileActions({ rootId, scanning, mode, onTrashed, onError }: Options): FileActions {
  const [menu, setMenu] = useState<{ x: number; y: number; id: number } | null>(null);
  const [confirm, setConfirm] = useState<{ items: Item[]; path: string } | null>(null);
  const [busy, setBusy] = useState(false);

  const closeMenu = useCallback(() => {
    setMenu(null);
  }, []);

  const openMenu = useCallback((e: React.MouseEvent, id: number) => {
    e.preventDefault();
    setMenu({ x: e.clientX, y: e.clientY, id });
  }, []);

  const trash = useCallback(
    (ids: number[]) => {
      const wanted = ids.filter((id) => id !== rootId);
      if (wanted.length === 0) {
        onError(ROOT_BLOCKED);
        return;
      }
      if (scanning) {
        onError(SCAN_BLOCKED);
        return;
      }
      Promise.all([
        Promise.all(wanted.map((id) => Disk.Node(id))),
        wanted.length === 1 ? Disk.Path(wanted[0] ?? 0) : "",
      ])
        .then(([items, path]) => {
          setConfirm({ items, path });
        })
        .catch((e: unknown) => {
          onError(errorText(e));
        });
    },
    [rootId, scanning, onError],
  );

  const report = (p: Promise<void>) => {
    p.catch((e: unknown) => {
      onError(errorText(e));
    });
  };

  const doTrash = () => {
    if (!confirm) {
      return;
    }
    const { items } = confirm;
    setBusy(true);
    Disk.Trash(items.map((i) => i.id))
      .then((results) => {
        const ok = new Set((results ?? []).filter((r) => r.ok).map((r) => r.id));
        const failed = (results ?? []).filter((r) => !r.ok);
        if (ok.size > 0) {
          onTrashed(items.filter((i) => ok.has(i.id)));
        }
        const first = failed[0];
        if (first) {
          const name = items.find((i) => i.id === first.id)?.name ?? "";
          onError(
            failed.length === 1
              ? `Could not move “${name}” to the ${trashName}: ${first.error ?? ""}`
              : `Could not move ${failed.length} of ${items.length} items to the ${trashName}. “${name}”: ${first.error ?? ""}`,
          );
        }
      })
      .catch((e: unknown) => {
        onError(errorText(e));
      })
      .finally(() => {
        setBusy(false);
        setConfirm(null);
      });
  };

  const menuItems = (id: number): MenuItem[] => {
    const trashBlocked = id === rootId ? ROOT_BLOCKED : scanning ? SCAN_BLOCKED : undefined;
    return [
      {
        label: revealLabel,
        icon: FolderSearch,
        onSelect: () => {
          report(Disk.Reveal(id));
        },
      },
      {
        label: "Open",
        icon: ExternalLink,
        onSelect: () => {
          report(Disk.Open(id));
        },
      },
      {
        label: "Copy path",
        icon: Clipboard,
        onSelect: () => {
          report(Disk.CopyPath(id));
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

  const total = confirm?.items.reduce((sum, i) => sum + sizeOf(i, mode), 0) ?? 0;
  const element = (
    <>
      {menu && <ContextMenu x={menu.x} y={menu.y} items={menuItems(menu.id)} onClose={closeMenu} />}
      {confirm && (
        <ConfirmDialog
          title={
            confirm.items.length === 1
              ? `Move “${confirm.items[0]?.name ?? ""}” to the ${trashName}?`
              : `Move ${confirm.items.length} items to the ${trashName}?`
          }
          confirmLabel={`Move to ${trashName}`}
          busy={busy}
          onConfirm={doTrash}
          onCancel={() => {
            setConfirm(null);
          }}
        >
          {confirm.path && (
            <div className="font-mono text-[11px] break-all text-zinc-500 dark:text-zinc-400">{confirm.path}</div>
          )}
          {confirm.items.length > 1 && (
            <ul className="max-h-48 space-y-0.5 overflow-auto">
              {confirm.items.slice(0, LISTED).map((i) => (
                <li key={i.id} className="flex justify-between gap-3">
                  <span className="truncate">{i.name}</span>
                  <span className="tabular shrink-0 text-zinc-500">{formatBytes(sizeOf(i, mode))}</span>
                </li>
              ))}
              {confirm.items.length > LISTED && (
                <li className="text-zinc-500">and {formatCount(confirm.items.length - LISTED)} more</li>
              )}
            </ul>
          )}
          <p className="mt-3">
            <span className="tabular font-semibold text-zinc-900 dark:text-white">{formatBytes(total)}</span>
            {confirm.items.some((i) => i.isDir) &&
              ` in ${formatCount(confirm.items.reduce((n, i) => n + (i.isDir ? i.files : 1), 0))} files`}
            . You can restore {confirm.items.length === 1 ? "it" : "them"} from the {trashName}.
          </p>
        </ConfirmDialog>
      )}
    </>
  );

  return { openMenu, trash, element };
}
