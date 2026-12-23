import { useEffect, useState } from "react";
import { Events } from "@wailsio/runtime";
import { Updates, UpdateStatus } from "./api";
import { Kind, State, type Status } from "../../bindings/diskvis/internal/update/models";

export { Kind as InstallKind, State as UpdateState, type Status as UpdateInfo };

/** The state of updates (update_service.go), kept in step with the backend. */
export function useUpdateStatus(): Status | null {
  const [status, setStatus] = useState<Status | null>(null);
  useEffect(() => {
    let live = true;
    Updates.Status().then(
      (s) => {
        if (live) {
          setStatus(s);
        }
      },
      (e: unknown) => {
        console.error(e);
      },
    );
    const off = Events.On(UpdateStatus, (ev) => {
      setStatus(ev.data);
    });
    return () => {
      live = false;
      off();
    };
  }, []);
  return status;
}

/** How this copy was installed, for the settings. */
export function kindLabel(k: Kind): string {
  switch (k) {
    case Kind.KindInstaller:
      return "Installed with the installer";
    case Kind.KindPortable:
      return "Portable version";
    case Kind.KindMacApp:
      return "App bundle";
    case Kind.KindAppImage:
      return "AppImage";
    case Kind.KindPackage:
      return "Installed as a package";
    case Kind.$zero:
      return "";
  }
}

/** A download's progress, "" if its size is not known. */
export function percent(s: Status): string {
  return s.total > 0 ? `${Math.min(100, Math.round((s.downloaded / s.total) * 100))}%` : "";
}

/** When something happened, relative to now for the last day. */
export function whenText(ms: number, now = Date.now()): string {
  if (ms <= 0) {
    return "never";
  }
  const minutes = Math.round((now - ms) / 60000);
  if (minutes < 1) {
    return "just now";
  }
  if (minutes < 60) {
    return `${minutes} ${minutes === 1 ? "minute" : "minutes"} ago`;
  }
  const hours = Math.round(minutes / 60);
  if (hours < 24) {
    return `${hours} ${hours === 1 ? "hour" : "hours"} ago`;
  }
  return new Date(ms).toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

/**
 * The update worth a badge on the Settings button: a newer version that is
 * available or downloaded and ready, and not skipped. null otherwise.
 */
export function updateNotice(s: Status | null): { text: string; ready: boolean } | null {
  if (!s?.latest || s.skipped) {
    return null;
  }
  if (s.state === State.StateReady) {
    return { text: `DiskVis ${s.latest} is ready: restart to update`, ready: true };
  }
  if (s.state === State.StateAvailable) {
    return { text: `DiskVis ${s.latest} is available`, ready: false };
  }
  return null;
}
