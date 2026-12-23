import { useEffect, useState } from "react";
import { Clipboard } from "@wailsio/runtime";
import { ChevronDown, Copy, LoaderCircle, ShieldAlert, X } from "lucide-react";
import { Disk, type DeniedInfo, Elevation, type Progress, type StartupInfo } from "../lib/api";
import { formatCount } from "../lib/format";
import { displayName } from "../lib/display";
import { Name } from "./Name";

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

const folders = (n: number) => `${formatCount(n)} ${n === 1 ? "folder" : "folders"}`;

/**
 * Offers help with the folders a finished or stopped scan could not read for
 * lack of permission: on Windows rescanning as administrator, on macOS the
 * Full Disk Access setting, on Linux a command to run as root. Nothing is
 * elevated without a click. Give it the scan's generation as key, so a new
 * scan starts with a fresh banner.
 */
export function ElevationBanner({
  startup,
  progress,
  rootPath,
  onRescan,
  offer,
  otherTabs = 0,
}: {
  startup: StartupInfo | null;
  /** The progress of the scan shown, or null. */
  progress: Progress | null;
  rootPath: string | null;
  /** Scans rootPath again (after granting access). */
  onRescan: () => void;
  /** False when the user turned the offer off (Settings > Permissions). */
  offer: boolean;
  /** How many other tabs are open: they go along to the elevated window. */
  otherTabs?: number;
}) {
  const generation = progress?.generation ?? 0;
  const stopped = !!progress?.done;
  const denied = progress?.denied ?? 0;
  const [info, setInfo] = useState<{ generation: number; denied: DeniedInfo } | null>(null);
  const [dismissed, setDismissed] = useState(false);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);

  useEffect(() => {
    if (!stopped || denied === 0) {
      return;
    }
    let live = true;
    Disk.Denied(generation)
      .then((d) => {
        if (live) {
          setInfo({ generation, denied: d });
        }
      })
      .catch(() => {
        // Another scan was started meanwhile.
      });
    return () => {
      live = false;
    };
  }, [generation, stopped, denied]);

  const d = info?.generation === generation ? info.denied : null;
  if (!offer || !startup || !rootPath || !stopped || !d || d.count === 0 || dismissed) {
    return null;
  }

  const kind = startup.elevation;
  let text: string;
  let action: React.ReactNode = null;
  let hint: string;
  if (kind === Elevation.KindAdmin && !startup.elevated) {
    text = `${folders(d.count)} could not be read: access denied.`;
    hint = `${
      startup.adminUser
        ? "Windows will ask you to confirm. DiskVis then reopens as administrator and scans this folder again."
        : "Windows will ask for an administrator's user name and password. DiskVis then reopens as administrator and scans this folder again."
    }${otherTabs > 0 ? ` Your other ${otherTabs === 1 ? "tab reopens" : `${formatCount(otherTabs)} tabs reopen`} there too.` : ""}`;
    action = (
      <BannerButton
        disabled={busy}
        onClick={() => {
          setBusy(true);
          setMessage(null);
          Disk.RescanElevatedTabs(generation)
            .catch((e: unknown) => {
              setMessage(errorText(e));
            })
            .finally(() => {
              setBusy(false);
            });
        }}
      >
        {busy ? <LoaderCircle className="size-3.5 animate-spin" /> : <ShieldAlert className="size-3.5" />}
        Rescan as administrator
      </BannerButton>
    );
  } else if (kind === Elevation.KindAdmin) {
    text = `${folders(d.count)} could not be read, even as administrator.`;
    hint = "Windows keeps some system folders locked for everyone; their size is missing from the totals.";
  } else if (kind === Elevation.KindFullDiskAccess && d.protected) {
    text = `${folders(d.count)} could not be read: macOS privacy protection.`;
    hint = "Turn on DiskVis under Full Disk Access, then rescan. macOS may ask you to quit and reopen DiskVis first.";
    action = (
      <>
        <BannerButton
          onClick={() => {
            Disk.OpenFullDiskAccess().catch((e: unknown) => {
              setMessage(errorText(e));
            });
          }}
        >
          <ShieldAlert className="size-3.5" /> Grant Full Disk Access
        </BannerButton>
        <BannerButton onClick={onRescan}>Rescan</BannerButton>
      </>
    );
  } else if (kind === Elevation.KindSudo && !startup.elevated && d.command) {
    const command = d.command;
    text = `${folders(d.count)} could not be read: permission denied.`;
    hint = "To see them, scan as root in a terminal:";
    action = (
      <BannerButton
        onClick={() => {
          Clipboard.SetText(command).then(
            () => {
              setMessage("Command copied.");
            },
            (e: unknown) => {
              setMessage(errorText(e));
            },
          );
        }}
      >
        <Copy className="size-3.5" /> Copy command
      </BannerButton>
    );
  } else {
    return null; // nothing to offer: the status bar shows the count
  }

  const paths = d.paths ?? [];
  const more = d.count - paths.length;
  return (
    <div role="status" className="shrink-0 border-b border-warn/40 bg-warn/10 px-3 py-1.5 text-[12px] text-fg">
      <div className="flex items-center gap-2">
        <ShieldAlert className="size-4 shrink-0 text-warn-text" />
        <span className="min-w-0 flex-1">
          <span className="font-medium">{text}</span> <span className="opacity-80">{hint}</span>
          {message && <span className="ml-1 font-medium text-danger-text">{message}</span>}
        </span>
        <button
          className="flex shrink-0 items-center gap-0.5 rounded px-1.5 py-0.5 focus-ring hover:bg-hover"
          aria-expanded={open}
          title={paths.map(displayName).join("\n")}
          onClick={() => {
            setOpen((o) => !o);
          }}
        >
          Which? <ChevronDown className={`size-3.5 transition-transform ${open ? "rotate-180" : ""}`} />
        </button>
        {action}
        <button
          className="flex size-5 shrink-0 items-center justify-center rounded focus-ring hover:bg-hover"
          title="Dismiss"
          aria-label="Dismiss"
          onClick={() => {
            setDismissed(true);
          }}
        >
          <X className="size-3.5" />
        </button>
      </div>
      {kind === Elevation.KindSudo && d.command && (
        <code className="mt-1 block truncate rounded bg-sunken px-2 py-0.5 font-mono text-[11px] select-all">
          {d.command}
        </code>
      )}
      {open && (
        <ul className="mt-1 max-h-32 overflow-auto pl-6 font-mono text-[11px] select-text">
          {paths.map((p) => (
            <li key={p} className="truncate" title={displayName(p)}>
              <Name text={p} />
            </li>
          ))}
          {more > 0 && <li className="font-sans opacity-70">…and {formatCount(more)} more</li>}
        </ul>
      )}
    </div>
  );
}

function BannerButton({
  children,
  onClick,
  disabled,
}: {
  children: React.ReactNode;
  onClick: () => void;
  disabled?: boolean;
}) {
  return (
    <button
      disabled={disabled}
      onClick={onClick}
      className="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-md bg-accent px-2.5 font-medium text-on-accent shadow-sm focus-ring hover:bg-accent-hover disabled:opacity-60"
    >
      {children}
    </button>
  );
}
