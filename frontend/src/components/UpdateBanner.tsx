import { useState } from "react";
import { CircleArrowUp, ExternalLink, LoaderCircle, RefreshCw } from "lucide-react";
import { Updates } from "../lib/api";
import { percent, UpdateState, type UpdateInfo, updateNotice } from "../lib/updates";
import { errorText } from "../lib/errors";

/**
 * A quiet notice under the title bar when a new Moraina is out: "ready —
 * Restart to update" once it is downloaded and verified, or "available" with
 * an Update button (notify mode) or a link to the download page (when this
 * copy cannot update itself). "Later" hides it until the next start, "Skip
 * this version" for good.
 *
 * With `badged`, the Settings button carries an UpdateBadge for an available
 * or ready version instead, and the banner only shows what needs action
 * here: a download asked for from it, or a failed one.
 */
export function UpdateBanner({
  status,
  activeGeneration,
  badged = false,
}: {
  status: UpdateInfo | null;
  /** The scan of the tab shown, which is shown again after the restart; 0 for none. */
  activeGeneration: number;
  /** An UpdateBadge on the Settings button announces available and ready versions. */
  badged?: boolean;
}) {
  const [later, setLater] = useState<string | null>(null);
  // The user asked for the download here: its progress and errors show.
  const [requested, setRequested] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);

  if (!status?.latest || status.skipped || later === status.latest) {
    return null;
  }
  const s = status;
  const shown = badged
    ? s.state === UpdateState.StateError || (requested && s.state === UpdateState.StateDownloading)
    : s.state === UpdateState.StateReady ||
      s.state === UpdateState.StateAvailable ||
      (requested && (s.state === UpdateState.StateDownloading || s.state === UpdateState.StateError));
  if (!shown) {
    return null;
  }

  const openNotes = () => {
    Updates.OpenReleasePage().catch((e: unknown) => {
      setMessage(errorText(e));
    });
  };

  let text: React.ReactNode;
  let action: React.ReactNode = null;
  if (s.state === UpdateState.StateReady) {
    text = (
      <>
        <span className="font-medium">Moraina {s.latest} is ready.</span>{" "}
        <span className="opacity-80">Restarting installs it and reopens your tabs.</span>
      </>
    );
    action = (
      <BannerButton
        disabled={busy}
        onClick={() => {
          setBusy(true);
          setMessage(null);
          Updates.RestartToUpdate(activeGeneration)
            .catch((e: unknown) => {
              setMessage(errorText(e));
            })
            .finally(() => {
              setBusy(false);
            });
        }}
      >
        {busy ? <LoaderCircle className="size-3.5 animate-spin" /> : <RefreshCw className="size-3.5" />}
        Restart to update
      </BannerButton>
    );
  } else if (s.state === UpdateState.StateDownloading) {
    text = (
      <span className="font-medium">
        Downloading Moraina {s.latest}… <span className="tabular">{percent(s)}</span>
      </span>
    );
  } else if (s.canInstall) {
    text = <span className="font-medium">Moraina {s.latest} is available.</span>;
    action = (
      <BannerButton
        onClick={() => {
          setRequested(true);
          setMessage(null);
          void Updates.Download();
        }}
      >
        <CircleArrowUp className="size-3.5" /> Update
      </BannerButton>
    );
  } else {
    text = (
      <>
        <span className="font-medium">Moraina {s.latest} is available.</span>{" "}
        {s.note && <span className="opacity-80">{s.note}</span>}
      </>
    );
    action = (
      <BannerButton onClick={openNotes}>
        <ExternalLink className="size-3.5" /> Download page
      </BannerButton>
    );
  }
  const error = message ?? (s.state === UpdateState.StateError ? (s.error ?? null) : null);

  return (
    <div role="status" className="shrink-0 border-b border-accent/30 bg-accent/8 px-3 py-1.5 text-[12px] text-fg">
      <div className="flex items-center gap-2">
        <CircleArrowUp className="size-4 shrink-0 text-accent-text" aria-hidden />
        <span className="min-w-0 flex-1">
          {text}
          {error && <span className="ml-1 font-medium text-danger-text">{error}</span>}
        </span>
        {s.state !== UpdateState.StateDownloading && (
          <>
            <TextButton onClick={openNotes}>Release notes</TextButton>
            <TextButton
              onClick={() => {
                void Updates.SkipVersion(s.latest);
              }}
            >
              Skip this version
            </TextButton>
          </>
        )}
        {action}
        <TextButton
          title="Remind me at the next start"
          onClick={() => {
            setLater(s.latest);
          }}
        >
          Later
        </TextButton>
      </div>
    </div>
  );
}

function TextButton({ children, onClick, title }: { children: React.ReactNode; onClick: () => void; title?: string }) {
  return (
    <button
      title={title}
      onClick={onClick}
      className="shrink-0 rounded px-1.5 py-0.5 text-fg-muted focus-ring hover:bg-hover hover:text-fg"
    >
      {children}
    </button>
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

/**
 * A dot on the Settings button while a newer Moraina is available (accent)
 * or downloaded and ready to install (filled, with a ring). Put it inside the
 * button, which needs `relative`; name the button with updateNotice's text
 * too, since the dot itself is hidden from screen readers.
 */
export function UpdateBadge({ status }: { status: UpdateInfo | null }) {
  const notice = updateNotice(status);
  if (!notice) {
    return null;
  }
  return (
    <span
      aria-hidden
      data-testid="update-badge"
      title={notice.text}
      className={`pointer-events-none absolute top-0.5 right-0.5 size-2 rounded-full ring-2 ring-(--dv-titlebar) ${
        notice.ready ? "bg-accent" : "bg-accent/70"
      }`}
    />
  );
}
