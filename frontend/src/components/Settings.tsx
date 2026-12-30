import { useCallback, useEffect, useId, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { motion } from "motion/react";
import { MODAL_OVERLAY, useModal } from "../lib/modal";
import { OPTIONAL_COLUMNS, columnsOf } from "../lib/columns";
import { PANEL_TRANSITION, SPRING_PILL, SPRING_SHEET } from "../lib/motion";
import {
  BellRing,
  Brush,
  CircleArrowUp,
  CopyCheck,
  ExternalLink,
  FileCog,
  History,
  Keyboard,
  FolderOpen,
  FolderSearch,
  LoaderCircle,
  Plug,
  Plus,
  RefreshCw,
  RotateCcw,
  Settings as SettingsIcon,
  ShieldAlert,
  Sparkles,
  Trash2,
  TriangleAlert,
  X,
  type LucideIcon,
} from "lucide-react";
import { Disk, Integration, type IntegrationStatus, type Rule, Updates, type Volume } from "../lib/api";
import type { CommandLine, RulesInfo } from "../../bindings/moraina/internal/app/models";
import { SAFETY } from "../lib/safety";
import type { DriveAlert } from "../../bindings/moraina/internal/settings/models";
import {
  Density,
  ElevationOffer,
  type Settings,
  type SettingsState,
  type SettingsUpdate,
  SizeMode,
  Theme,
  TreemapColoring,
  Units,
} from "../lib/settings";
import { formatBytes } from "../lib/format";
import { MIN_SIZE_PRESETS } from "../lib/duplicates";
import { UpdateMode } from "../../bindings/moraina/internal/settings/models";
import { kindLabel, percent, UpdateState, useUpdateStatus, whenText } from "../lib/updates";
import { fileManagerName, isWindows, modKey, trashName } from "../lib/platform";
import { errorText } from "../lib/errors";
import { Name } from "./Name";
import { displayName } from "../lib/display";
import { Segmented } from "./Segmented";
import { ConfirmDialog } from "./ContextMenu";
import { ShortcutsDialog } from "./ShortcutsDialog";

export type SectionId =
  | "scan"
  | "snapshots"
  | "display"
  | "cleanup"
  | "duplicates"
  | "files"
  | "elevation"
  | "history"
  | "integration"
  | "updates";

/**
 * The sections, in order. To add one:
 *  1. a struct in internal/settings.Settings with its defaults in
 *     Defaults() and its clamping in Normalize() (the store already keeps
 *     unknown keys, so older builds leave them alone), then regenerate the
 *     bindings;
 *  2. its id in SectionId and an entry here;
 *  3. a section component below, rendered in the panel of SettingsSheet.
 */
const SECTIONS: { id: SectionId; label: string; icon: LucideIcon }[] = [
  { id: "scan", label: "Scanning", icon: FolderSearch },
  { id: "snapshots", label: "Saved scans", icon: History },
  { id: "display", label: "Display", icon: Brush },
  { id: "cleanup", label: "Cleanup", icon: Sparkles },
  { id: "duplicates", label: "Duplicates", icon: CopyCheck },
  { id: "files", label: "File actions", icon: Trash2 },
  { id: "elevation", label: "Permissions", icon: ShieldAlert },
  { id: "history", label: "Disk history & alerts", icon: BellRing },
  { id: "integration", label: "Integration", icon: Plug },
  { id: "updates", label: "Updates", icon: CircleArrowUp },
];

interface Props {
  state: SettingsState & { settings: Settings };
  /** runtime.GOOS of the backend. */
  platform: string;
  /** Scans the shown folder again, or undefined when nothing was scanned. */
  onRescan?: () => void;
  onClose: () => void;
  /** The section shown first, "scan" by default. */
  initialSection?: SectionId;
  /** The scan of the tab shown, shown again after restarting to update; 0 for none. */
  activeGeneration?: number;
}

/**
 * The settings, in a sheet at the right. Changes apply at once. Everything
 * behind it is inert while it is open; Escape closes it and focus returns to
 * where it was.
 */
export function SettingsSheet({ state, platform, onRescan, onClose, initialSection, activeGeneration = 0 }: Props) {
  const [section, setSection] = useState<SectionId>(initialSection ?? "scan");
  const [confirmReset, setConfirmReset] = useState(false);
  const [resetting, setResetting] = useState(false);
  const [shortcuts, setShortcuts] = useState(false);
  const titleId = useId();
  const { ref: modalRef, onKeyDown: onModalKey } = useModal({ onClose });

  const onNavKey = (e: React.KeyboardEvent) => {
    const ids = SECTIONS.map((s) => s.id);
    const i = ids.indexOf(section);
    const next =
      e.key === "ArrowDown"
        ? ids[(i + 1) % ids.length]
        : e.key === "ArrowUp"
          ? ids[(i - 1 + ids.length) % ids.length]
          : e.key === "Home"
            ? ids[0]
            : e.key === "End"
              ? ids[ids.length - 1]
              : undefined;
    if (next) {
      e.preventDefault();
      setSection(next);
      document.getElementById(`settings-tab-${next}`)?.focus();
    }
  };

  const { settings: s, update } = state;
  const label = SECTIONS.find((x) => x.id === section)?.label ?? "";

  return createPortal(
    <motion.div
      ref={modalRef}
      initial={{ opacity: 0 }}
      animate={{ opacity: 1 }}
      exit={{ opacity: 0 }}
      transition={{ duration: 0.16 }}
      className={`${MODAL_OVERLAY} flex justify-end bg-black/25 backdrop-blur-[2px] dark:bg-black/45`}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
      onKeyDown={onModalKey}
    >
      <motion.div
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        initial={{ opacity: 0, x: 32 }}
        animate={{ opacity: 1, x: 0 }}
        exit={{ opacity: 0, x: 24, transition: { duration: 0.14, ease: [0.2, 0, 0, 1] } }}
        transition={SPRING_SHEET}
        className="flex h-full w-[min(760px,100%)] flex-col border-l border-line bg-canvas shadow-[0_0_48px_rgb(0_0_0/0.22)]"
      >
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-line bg-surface px-4">
          <SettingsIcon className="size-4 text-fg-muted" aria-hidden />
          <h2 id={titleId} className="text-[15px] font-semibold">
            Settings
          </h2>
          {state.error && (
            <span role="alert" className="ml-2 flex min-w-0 items-center gap-1 truncate text-[12px] text-danger-text">
              <TriangleAlert className="size-3.5 shrink-0" /> {state.error}
            </span>
          )}
          <div className="flex-1" />
          <button
            className="flex size-8 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
            title="Close (Esc)"
            aria-label="Close settings"
            onClick={onClose}
          >
            <X className="size-4" />
          </button>
        </header>
        <div className="flex min-h-0 flex-1">
          <nav
            role="tablist"
            aria-orientation="vertical"
            aria-label="Settings sections"
            className="flex w-48 shrink-0 flex-col gap-0.5 border-r border-line bg-canvas p-2.5"
            onKeyDown={onNavKey}
          >
            {SECTIONS.map(({ id, label, icon: Icon }) => {
              const active = section === id;
              return (
                <button
                  key={id}
                  id={`settings-tab-${id}`}
                  role="tab"
                  aria-selected={active}
                  aria-controls="settings-panel"
                  tabIndex={active ? 0 : -1}
                  onClick={() => {
                    setSection(id);
                  }}
                  className={`relative flex h-8 items-center gap-2 rounded-lg px-2.5 text-left font-medium focus-ring transition-colors ${
                    active ? "text-fg" : "text-fg-muted hover:bg-hover hover:text-fg"
                  }`}
                >
                  {active && (
                    <motion.span
                      layoutId="settings-nav-pill"
                      aria-hidden
                      transition={SPRING_PILL}
                      className="absolute inset-0 rounded-lg bg-raised ring-1 ring-line"
                    />
                  )}
                  <Icon
                    className={`relative z-10 size-4 shrink-0 ${active ? "text-accent-text" : ""}`}
                    strokeWidth={1.75}
                  />
                  <span className="relative z-10">{label}</span>
                </button>
              );
            })}
          </nav>
          <div
            id="settings-panel"
            role="tabpanel"
            aria-labelledby={`settings-tab-${section}`}
            className="min-w-0 flex-1 overflow-y-auto bg-surface px-6 py-5"
          >
            <motion.div
              key={section}
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              transition={PANEL_TRANSITION}
            >
              <h3 className="mb-4 text-[20px] font-semibold tracking-tight">{label}</h3>
              {section === "scan" && <ScanSection s={s} update={update} onRescan={onRescan} />}
              {section === "snapshots" && <SnapshotsSection s={s} update={update} />}
              {section === "display" && <DisplaySection s={s} update={update} />}
              {section === "cleanup" && <CleanupSection s={s} update={update} />}
              {section === "duplicates" && <DuplicatesSection s={s} update={update} />}
              {section === "files" && <FilesSection s={s} update={update} />}
              {section === "elevation" && <ElevationSection s={s} update={update} platform={platform} />}
              {section === "history" && <HistorySection s={s} update={update} platform={platform} />}
              {section === "integration" && <IntegrationSection s={s} update={update} platform={platform} />}
              {section === "updates" && <UpdatesSection s={s} update={update} activeGeneration={activeGeneration} />}
            </motion.div>
          </div>
        </div>
        {/* Far from Close, and confirmed: it undoes every choice at once. */}
        <footer className="flex h-12 shrink-0 items-center gap-2 border-t border-line bg-surface px-4">
          <SmallButton
            onClick={() => {
              setConfirmReset(true);
            }}
            title="Restore every setting to its default"
          >
            <RotateCcw className="size-3.5" /> Reset to defaults…
          </SmallButton>
          <div className="flex-1" />
          <SmallButton
            onClick={() => {
              setShortcuts(true);
            }}
            title={`All keyboard shortcuts (? or ${modKey}/)`}
          >
            <Keyboard className="size-3.5" /> Keyboard shortcuts
          </SmallButton>
        </footer>
      </motion.div>
      {shortcuts && (
        <ShortcutsDialog
          onClose={() => {
            setShortcuts(false);
          }}
        />
      )}
      {confirmReset && (
        <ConfirmDialog
          title="Reset every setting to its default?"
          confirmLabel="Reset"
          busy={resetting}
          onCancel={() => {
            setConfirmReset(false);
          }}
          onConfirm={() => {
            setResetting(true);
            void state.reset().finally(() => {
              setResetting(false);
              setConfirmReset(false);
            });
          }}
        >
          Your exclusions, protected paths, hidden matches, alert thresholds and every other choice here are replaced by
          the defaults. This cannot be undone.
        </ConfirmDialog>
      )}
    </motion.div>,
    document.body,
  );
}

interface SectionProps {
  s: Settings;
  update: (change: SettingsUpdate) => Promise<Settings | null>;
}

function ScanSection({ s, update, onRescan }: SectionProps & { onRescan?: () => void }) {
  const scan = s.scan;
  const set = (patch: Partial<Settings["scan"]>) => update((v) => ({ ...v, scan: { ...v.scan, ...patch } }));
  return (
    <>
      <Note>
        <span>These apply to the next scan.</span>
        {onRescan && (
          <SmallButton onClick={onRescan}>
            <RefreshCw className="size-3.5" /> Rescan now
          </SmallButton>
        )}
      </Note>
      <Group title="Excluded files and folders">
        <p className="mb-2 text-[12px] text-fg-muted">
          A name or pattern skips every file and folder called that (<Code>node_modules</Code>, <Code>*.tmp</Code>; *
          and ? are wildcards); an absolute path skips that one item. Excluded folders stay in the tree, marked
          “excluded” and without a size; excluded files are left out. Neither counts in the totals.
        </p>
        <StringList
          label="Exclusion"
          placeholder={
            isWindows ? "node_modules, *.tmp or C:\\path\\to\\folder" : "node_modules, *.tmp or /path/to/folder"
          }
          values={scan.exclude ?? []}
          onChange={(exclude) => set({ exclude })}
          pick={(v) => v.scan.exclude}
          invalid="Not added: a path must be absolute."
          browse
        />
      </Group>
      <Group title="Reading">
        <SwitchRow
          label="Cross into other drives and mounts"
          description="Off: a scan stays on the drive it started on, and drives mounted inside the folder show as mount points."
          checked={scan.crossFilesystems}
          onChange={(crossFilesystems) => set({ crossFilesystems })}
        />
        <SwitchRow
          label="Follow symbolic links and junctions"
          description="Counts what links to folders outside the scanned folder point to. Each target is counted once; loops and links back into the folder are not followed, and nor are links to other drives unless crossing them is on."
          checked={scan.followLinks}
          onChange={(followLinks) => set({ followLinks })}
        />
        <SwitchRow
          label="Skip cloud-only folders"
          description="Folders whose contents are only in OneDrive or a similar service are not read: reading them would download their listing. Their size is missing from the totals."
          checked={scan.skipCloud}
          onChange={(skipCloud) => set({ skipCloud })}
        />
        <Row
          label="Folders read in parallel"
          description="Automatic suits local disks. Fewer can be kinder to network drives and old hard disks."
        >
          <WorkersInput value={scan.workers} onChange={(workers) => set({ workers })} />
        </Row>
      </Group>
      <Group title="Live refresh">
        <SwitchRow
          label="Keep the scan up to date"
          description="After a scan, Moraina watches the folder and shows new, deleted and growing files within seconds, without scanning again. Applies at once. Saved scans, stopped scans and most network folders are not watched."
          checked={scan.live}
          onChange={(live) => set({ live })}
        />
      </Group>
      <Group title="Startup">
        <SwitchRow
          label="Reopen the last scanned folder"
          description={
            scan.lastPath
              ? `Scans ${scan.lastPath} when Moraina starts. A folder given on the command line comes first.`
              : "Scans the folder scanned last when Moraina starts. A folder given on the command line comes first."
          }
          checked={scan.reopenLast}
          onChange={(reopenLast) => set({ reopenLast })}
        />
      </Group>
    </>
  );
}

/** The most autosaves kept per folder (internal/settings.MaxAutosaveKeep). */
const MAX_AUTOSAVE_KEEP = 1000;

function SnapshotsSection({ s, update }: SectionProps) {
  const v = s.snapshots;
  const set = (patch: Partial<Settings["snapshots"]>) =>
    update((cur) => ({ ...cur, snapshots: { ...cur.snapshots, ...patch } }));
  return (
    <Group title="Autosave">
      <SwitchRow
        label="Save every finished scan"
        description="Finished scans are kept in Moraina’s settings folder, so they show under Recent scans and the next scan of the same folder can be compared with them. Stopped scans and opened files are not saved."
        checked={v.autosave}
        onChange={(autosave) => set({ autosave })}
      />
      <Row
        label="Scans kept per folder"
        description="The oldest autosaves of a folder are deleted beyond this. Scans you saved yourself are never deleted."
      >
        <NumberInput
          label="Scans kept per folder"
          value={v.autosaveKeep}
          min={1}
          max={MAX_AUTOSAVE_KEEP}
          disabled={!v.autosave}
          onChange={(autosaveKeep) => set({ autosaveKeep })}
        />
      </Row>
      <SwitchRow
        label="Reopen the last session’s tabs"
        description="When Moraina starts, the tabs open when it was closed come back from their saved scans, without scanning again (rescan a tab to bring it up to date). Tabs still scanning or stopped have no saved scan and are left out; so are all tabs while autosave is off, except saved scans you opened."
        checked={v.restoreTabs}
        onChange={(restoreTabs) => set({ restoreTabs })}
      />
    </Group>
  );
}

function DisplaySection({ s, update }: SectionProps) {
  const d = s.display;
  const columns = columnsOf(d.columns);
  const set = (patch: Partial<Settings["display"]>) => update((v) => ({ ...v, display: { ...v.display, ...patch } }));
  return (
    <>
      <Group title="Appearance">
        <Row label="Theme">
          <Segmented
            label="Theme"
            value={d.theme}
            options={[
              [Theme.ThemeSystem, "System"],
              [Theme.ThemeLight, "Light"],
              [Theme.ThemeDark, "Dark"],
            ]}
            onChange={(theme) => set({ theme })}
          />
        </Row>
        <Row label="Row density" description="How tightly the tree and the lists are packed.">
          <Segmented
            label="Row density"
            value={d.density}
            options={[
              [Density.DensityComfortable, "Comfortable"],
              [Density.DensityCompact, "Compact"],
            ]}
            onChange={(density) => set({ density })}
          />
        </Row>
      </Group>
      <Group title="Tree columns">
        {OPTIONAL_COLUMNS.map((c) => (
          <SwitchRow
            key={c.id}
            label={c.title}
            description={c.description}
            checked={columns.includes(c.id)}
            onChange={(on) => {
              const next = new Set(columns);
              if (on) {
                next.add(c.id);
              } else {
                next.delete(c.id);
              }
              void set({ columns: OPTIONAL_COLUMNS.filter((x) => next.has(x.id)).map((x) => x.id) });
            }}
          />
        ))}
      </Group>
      <Group title="Sizes">
        <Row label="Measure by" description="The toolbar switch changes this too.">
          <Segmented
            label="Measure by"
            value={d.sizeMode}
            options={[
              [SizeMode.SizeLogical, "Size"],
              [SizeMode.SizeOnDisk, "On disk"],
            ]}
            onChange={(sizeMode) => set({ sizeMode })}
          />
        </Row>
        <Row
          label="Units"
          description={`1 GiB is 1024³ bytes (${formatBytes(1024 ** 3, "decimal")}); 1 GB is 1000³ bytes (${formatBytes(1e9, "binary")}).`}
        >
          <Segmented
            label="Units"
            value={d.units}
            options={[
              [Units.UnitsBinary, "KiB, MiB, GiB"],
              [Units.UnitsDecimal, "kB, MB, GB"],
            ]}
            onChange={(units) => set({ units })}
          />
        </Row>
      </Group>
      <Group title="Hidden items">
        <SwitchRow
          label="Show hidden and system files"
          description={
            isWindows
              ? "Files and folders marked hidden or system. Off, they are left out of the tree, the treemap and the largest files, but they still count in their folders' sizes and the totals."
              : "Names starting with a dot. Off, they are left out of the tree, the treemap and the largest files, but they still count in their folders' sizes and the totals."
          }
          checked={d.showHidden}
          onChange={(showHidden) => set({ showHidden })}
        />
      </Group>
      <Group title="Treemap">
        <Row
          label="Color tiles by"
          description="Folder: one color per subfolder. Type: video, images, archives and so on. Age: when files were last modified. The chooser under the treemap changes this too; while comparing scans, tiles show growth."
        >
          <Segmented
            label="Color tiles by"
            value={s.treemap.coloring}
            options={[
              [TreemapColoring.ColorByFolder, "Folder"],
              [TreemapColoring.ColorByType, "Type"],
              [TreemapColoring.ColorByAge, "Age"],
            ]}
            onChange={(coloring) => update((v) => ({ ...v, treemap: { ...v.treemap, coloring } }))}
          />
        </Row>
      </Group>
    </>
  );
}

function CleanupSection({ s, update }: SectionProps) {
  const c = s.cleanup;
  const set = (patch: Partial<Settings["cleanup"]>) => update((v) => ({ ...v, cleanup: { ...v.cleanup, ...patch } }));
  const [info, setInfo] = useState<RulesInfo | null>(null);
  const [message, setMessage] = useState<string | null>(null);

  const reload = useCallback(() => {
    Disk.CleanupRules().then(setInfo, (e: unknown) => {
      setMessage(errorText(e));
    });
  }, []);
  useEffect(() => {
    reload();
    // The rules file is edited in another app: read it again on return.
    window.addEventListener("focus", reload);
    return () => {
      window.removeEventListener("focus", reload);
    };
  }, [reload]);

  const disabled = new Set(c.disabledRules ?? []);
  const rules = info?.rules ?? [];
  const errors = info?.errors ?? [];
  const toggleRule = (r: Rule, on: boolean) =>
    update((v) => {
      const list = (v.cleanup.disabledRules ?? []).filter((id) => id !== r.id);
      return { ...v, cleanup: { ...v.cleanup, disabledRules: on ? list : [...list, r.id] } };
    });

  return (
    <>
      <Note>Changes to the rules apply to the next scan; the staleness threshold and ignored items at once.</Note>
      <Group title="Staleness">
        <Row
          label="Untouched for at least"
          description="Matches with nothing changed for this long are called out as stale in the Cleanup tab."
        >
          <NumberInput
            label="Months"
            value={c.staleMonths}
            min={1}
            max={120}
            suffix="months"
            onChange={(staleMonths) => set({ staleMonths })}
          />
        </Row>
      </Group>
      <Group title="Your own rules">
        <p className="mb-2 text-[12px] text-fg-muted">
          Add rules in a file of your own; it uses the format of the built-in rules and opens with an example.
        </p>
        <div className="flex flex-wrap items-center gap-2">
          <SmallButton
            onClick={() => {
              setMessage(null);
              Disk.OpenRulesFile().then(reload, (e: unknown) => {
                setMessage(errorText(e));
              });
            }}
          >
            <FileCog className="size-3.5" /> Open rules file
          </SmallButton>
          <SmallButton onClick={reload}>
            <RefreshCw className="size-3.5" /> Reload
          </SmallButton>
          {info && (
            <span
              className="min-w-0 truncate font-mono text-[11px] text-fg-subtle select-text"
              title={displayName(info.path)}
            >
              <Name text={info.path} />
            </span>
          )}
        </div>
        {message && <p className="mt-2 text-[12px] text-danger-text">{message}</p>}
        {info && (
          <p className="mt-2 text-[12px] text-fg-muted">
            {info.userRules === 0 && errors.length === 0
              ? "No rules of your own yet."
              : `${info.userRules} ${info.userRules === 1 ? "rule" : "rules"} of your own in use.`}
          </p>
        )}
        {errors.length > 0 && (
          <div
            role="alert"
            className="mt-2 rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-[12px] text-warn-text"
          >
            <div className="mb-1 flex items-center gap-1.5 font-semibold">
              <TriangleAlert className="size-3.5" /> Left out of your rules file:
            </div>
            <ul className="list-disc space-y-0.5 pl-5 select-text">
              {errors.map((e) => (
                <li key={e}>{e}</li>
              ))}
            </ul>
          </div>
        )}
      </Group>
      <Group title="Rules">
        <ul className="divide-y divide-line overflow-hidden rounded-lg border border-line bg-surface">
          {rules.map((r) => (
            <li key={r.id}>
              <label className="flex cursor-default items-start gap-3 px-3 py-2 hover:bg-hover">
                <input
                  type="checkbox"
                  className="mt-0.5 size-4 shrink-0 accent-(--color-accent)"
                  checked={!disabled.has(r.id)}
                  onChange={(e) => {
                    void toggleRule(r, e.target.checked);
                  }}
                />
                <span className="min-w-0 flex-1">
                  <span className="flex items-center gap-2">
                    <span className={`font-medium ${disabled.has(r.id) ? "text-fg-subtle" : ""}`}>{r.name}</span>
                    <span
                      className={`shrink-0 rounded px-1.5 text-[11px] leading-4 ${SAFETY[r.safety].chip}`}
                      title={SAFETY[r.safety].hint}
                    >
                      {SAFETY[r.safety].label}
                    </span>
                    {r.user && (
                      <span className="shrink-0 rounded bg-sunken px-1.5 text-[11px] leading-4 text-fg-muted">
                        yours
                      </span>
                    )}
                  </span>
                  <span className="mt-0.5 line-clamp-2 block text-[12px] text-fg-subtle">{r.description}</span>
                </span>
              </label>
            </li>
          ))}
        </ul>
      </Group>
      <Group title="Hidden matches">
        <p className="mb-2 text-[12px] text-fg-muted">
          Matches you chose not to see again in the Cleanup tab (right-click an item there).
        </p>
        {(c.ignored ?? []).length === 0 ? (
          <p className="text-[12px] text-fg-subtle">None.</p>
        ) : (
          <ul className="divide-y divide-line overflow-hidden rounded-lg border border-line bg-surface">
            {(c.ignored ?? []).map((p) => (
              <li key={p} className="flex h-9 items-center gap-2 pr-1.5 pl-3">
                <span className="min-w-0 flex-1 truncate font-mono text-[12px] select-text" title={displayName(p)}>
                  <Name text={p} />
                </span>
                <SmallButton
                  onClick={() => {
                    void set({ ignored: (c.ignored ?? []).filter((x) => x !== p) });
                  }}
                >
                  Show again
                </SmallButton>
              </li>
            ))}
          </ul>
        )}
      </Group>
    </>
  );
}

function DuplicatesSection({ s, update }: SectionProps) {
  const minSize = s.duplicates.minSize;
  const sizes = [...new Set([...MIN_SIZE_PRESETS, minSize])].sort((a, b) => a - b);
  return (
    <Group title="Finding duplicates">
      <Row
        label="Smallest file compared"
        description="The Duplicates tab starts with this; it can be changed there for one search. Small files are many and free little space."
      >
        <select
          aria-label="Smallest file compared"
          value={minSize}
          onChange={(e) => {
            const v = Number(e.target.value);
            void update((cur) => ({ ...cur, duplicates: { ...cur.duplicates, minSize: v } }));
          }}
          className="h-7 rounded-md border border-control bg-surface px-2 focus-ring"
        >
          {sizes.map((n) => (
            <option key={n} value={n}>
              {n <= 1 ? "Any size" : `${formatBytes(n)} or more`}
            </option>
          ))}
        </select>
      </Row>
    </Group>
  );
}

function FilesSection({ s, update }: SectionProps) {
  const f = s.fileActions;
  const set = (patch: Partial<Settings["fileActions"]>) =>
    update((v) => ({ ...v, fileActions: { ...v.fileActions, ...patch } }));
  return (
    <>
      <Group title="Confirmation">
        <SwitchRow
          label={`Ask before moving a single file to the ${trashName}`}
          description={`Folders and several items at once are always confirmed: they can hold far more than you expect. A file can be restored from the ${trashName} either way.`}
          checked={f.confirmSingleFile}
          onChange={(confirmSingleFile) => set({ confirmSingleFile })}
        />
      </Group>
      <Group title="Protected paths">
        <p className="mb-2 text-[12px] text-fg-muted">
          These are never moved to the {trashName}, and neither is any folder that contains one.
        </p>
        <StringList
          label="Protected path"
          placeholder={isWindows ? "C:\\Users\\me\\Documents" : "/home/me/Documents"}
          values={f.protected ?? []}
          onChange={(list) => set({ protected: list })}
          pick={(v) => v.fileActions.protected}
          invalid="Not added: use an absolute path."
          browse
        />
      </Group>
    </>
  );
}

function ElevationSection({ s, update, platform }: SectionProps & { platform: string }) {
  const help =
    platform === "windows"
      ? "offers to rescan as administrator (Windows asks you to confirm)"
      : platform === "darwin"
        ? "offers to open the Full Disk Access setting"
        : "offers a command that scans the folder as root";
  return (
    <Group title="Folders that could not be read">
      <Row
        label="When a scan is denied access"
        description={`A banner then ${help}. Moraina never elevates on its own.`}
      >
        <Segmented
          label="When a scan is denied access"
          value={s.elevation.offer}
          options={[
            [ElevationOffer.ElevationAsk, "Offer help"],
            [ElevationOffer.ElevationNever, "Never"],
          ]}
          onChange={(offer) => update((v) => ({ ...v, elevation: { ...v.elevation, offer } }))}
        />
      </Row>
    </Group>
  );
}

function UpdatesSection({ s, update, activeGeneration }: SectionProps & { activeGeneration: number }) {
  const status = useUpdateStatus();
  const [busy, setBusy] = useState<"check" | "restart" | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const run = (what: "check" | "restart", call: () => Promise<unknown>) => {
    setBusy(what);
    setMessage(null);
    call()
      .catch((e: unknown) => {
        setMessage(errorText(e));
      })
      .finally(() => {
        setBusy(null);
      });
  };
  const openNotes = () => {
    Updates.OpenReleasePage().catch((e: unknown) => {
      setMessage(errorText(e));
    });
  };
  if (!status) {
    return null;
  }
  const st = status;
  const disabled = st.state === UpdateState.StateDisabled;
  const newer = st.state === UpdateState.StateAvailable || st.state === UpdateState.StateReady;
  const working = st.state === UpdateState.StateChecking || st.state === UpdateState.StateDownloading;

  let line: ReactNode = null;
  switch (st.state) {
    case UpdateState.StateChecking:
      line = (
        <>
          <LoaderCircle className="size-3.5 animate-spin" /> Checking for updates…
        </>
      );
      break;
    case UpdateState.StateDownloading:
      line = (
        <>
          <LoaderCircle className="size-3.5 animate-spin" /> Downloading Moraina {st.latest}… {percent(st)}
        </>
      );
      break;
    case UpdateState.StateReady:
      line = (
        <span className="font-medium text-fg">Moraina {st.latest} is downloaded and verified: restart to update.</span>
      );
      break;
    case UpdateState.StateAvailable:
      line = (
        <span className="font-medium text-fg">
          Moraina {st.latest} is available{st.skipped ? " (skipped)" : ""}.
        </span>
      );
      break;
    case UpdateState.StateUpToDate:
      line = "Moraina is up to date.";
      break;
    case UpdateState.StateError:
      line = <span className="text-danger-text">Could not update: {st.error}</span>;
      break;
    case UpdateState.StateIdle:
      line = "Not checked yet.";
      break;
    case UpdateState.StateUnavailable:
      line = "No published release can be seen.";
      break;
    case UpdateState.StateDisabled:
    case UpdateState.$zero:
      break;
  }

  return (
    <>
      <Group title="Version">
        <div className="flex items-start gap-4 border-b border-line py-3">
          <CircleArrowUp className="mt-0.5 size-8 shrink-0 text-accent-text" strokeWidth={1.5} aria-hidden />
          <div className="min-w-0 flex-1">
            <div className="text-[15px] font-semibold">Moraina {st.current}</div>
            <div className="mt-0.5 text-[12px] text-fg-muted">
              {[kindLabel(st.kind), disabled ? "" : `Last checked ${whenText(st.lastCheck)}`]
                .filter(Boolean)
                .join(" · ")}
            </div>
            {line && (
              <div role="status" className="mt-2 flex items-center gap-1.5 text-[12px] text-fg-muted">
                {line}
              </div>
            )}
            {st.note && (newer || disabled || st.state === UpdateState.StateUnavailable) && (
              <div className="mt-1 text-[12px] leading-relaxed text-fg-muted">{st.note}</div>
            )}
            {message && (
              <div role="alert" className="mt-1 text-[12px] font-medium text-danger-text">
                {message}
              </div>
            )}
          </div>
          <div className="flex shrink-0 flex-col items-end gap-1.5">
            {!disabled && (
              <SmallButton
                disabled={busy !== null || working}
                onClick={() => {
                  run("check", () => Updates.CheckNow());
                }}
              >
                {busy === "check" ? (
                  <LoaderCircle className="size-3.5 animate-spin" />
                ) : (
                  <RefreshCw className="size-3.5" />
                )}
                Check now
              </SmallButton>
            )}
            {st.state === UpdateState.StateReady && (
              <button
                disabled={busy !== null}
                onClick={() => {
                  run("restart", () => Updates.RestartToUpdate(activeGeneration));
                }}
                className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md bg-accent px-2.5 font-medium text-on-accent shadow-sm focus-ring hover:bg-accent-hover disabled:opacity-60"
              >
                {busy === "restart" ? (
                  <LoaderCircle className="size-3.5 animate-spin" />
                ) : (
                  <RefreshCw className="size-3.5" />
                )}
                Restart now
              </button>
            )}
            {st.state === UpdateState.StateAvailable && st.canInstall && (
              <SmallButton
                onClick={() => {
                  run("check", () => Updates.Download());
                }}
                disabled={busy !== null}
              >
                <CircleArrowUp className="size-3.5" /> Download
              </SmallButton>
            )}
            {st.releaseUrl && (
              <SmallButton onClick={openNotes} title="Open the release page in the browser">
                <ExternalLink className="size-3.5" /> {newer ? "Release notes" : "Releases"}
              </SmallButton>
            )}
          </div>
        </div>
        {st.skipped && (
          <div className="flex items-center gap-2 py-2 text-[12px] text-fg-muted">
            <span className="min-w-0 flex-1">You skipped Moraina {st.latest}: it is not announced.</span>
            <SmallButton
              onClick={() => {
                void Updates.SkipVersion("");
              }}
            >
              Announce it again
            </SmallButton>
          </div>
        )}
      </Group>
      {!disabled && (
        <Group title="Updates">
          <Row
            label="New versions"
            description={
              s.updates.mode === UpdateMode.UpdatesAuto
                ? "Downloaded in the background and checked against the release's signed checksums, then installed when Moraina restarts. Moraina looks once a day."
                : s.updates.mode === UpdateMode.UpdatesNotify
                  ? "Moraina looks once a day and tells you when a new version is out; nothing is downloaded until you choose to."
                  : "Moraina never looks on its own; Check now still does."
            }
          >
            <Segmented
              label="New versions"
              value={s.updates.mode}
              options={[
                [UpdateMode.UpdatesAuto, "Automatic"],
                [UpdateMode.UpdatesNotify, "Notify only"],
                [UpdateMode.UpdatesOff, "Off"],
              ]}
              onChange={(mode) => update((v) => ({ ...v, updates: { ...v.updates, mode } }))}
            />
          </Row>
        </Group>
      )}
    </>
  );
}

const HISTORY_OFF = "0";

function IntegrationSection({ s, update, platform }: SectionProps & { platform: string }) {
  const v = s.integration;
  const set = (patch: Partial<Settings["integration"]>) =>
    update((cur) => ({ ...cur, integration: { ...cur.integration, ...patch } }));
  const [status, setStatus] = useState<IntegrationStatus | null>(null);
  const [busy, setBusy] = useState<IntegrationAction | null>(null);
  // The outcome of the last action, shown under its row.
  const [result, setResult] = useState<{ what: IntegrationAction; ok: boolean; text: string } | null>(null);
  useEffect(() => {
    Integration.Status().then(setStatus, (e: unknown) => {
      console.error(e);
    });
  }, []);

  const trayName = platform === "darwin" ? "menu bar" : "notification area";
  const tray = platform === "darwin" ? "menu bar" : "tray";

  const act = (what: IntegrationAction, call: () => Promise<IntegrationStatus>, done: string) => {
    setBusy(what);
    setResult(null);
    call()
      .then((st) => {
        setStatus(st);
        setResult({ what, ok: true, text: done });
      })
      .catch((e: unknown) => {
        setResult({ what, ok: false, text: errorText(e) });
        Integration.Status().then(setStatus, console.error);
      })
      .finally(() => {
        setBusy(null);
      });
  };

  const autostart = status?.autostart;
  const menu = status?.contextMenu;
  const readOnly = !!status?.elevated && platform === "windows";
  const resultFor = (what: IntegrationAction) =>
    result?.what === what && (
      <p role="status" className={`mt-1.5 text-[12px] ${result.ok ? "text-fg-muted" : "text-danger-text"}`}>
        {result.text}
      </p>
    );

  return (
    <>
      {readOnly && (
        <Note>
          <TriangleAlert className="size-3.5 shrink-0" />
          Moraina runs as administrator: start it normally to change starting with the system or the context menu, so
          that they are set up for your account.
        </Note>
      )}
      {status?.tray && !status.trayAvailable && (
        <Note>
          <TriangleAlert className="size-3.5 shrink-0" />
          {status.trayNote}
        </Note>
      )}
      <Group title={platform === "darwin" ? "Menu bar" : "Tray icon"}>
        <SwitchRow
          label={`Show Moraina in the ${trayName}`}
          description="Its menu lists your drives with their free space; pick one to scan it."
          checked={v.tray}
          onChange={(on) => set({ tray: on, closeToTray: on && v.closeToTray })}
        />
        <SwitchRow
          label={`Keep running in the ${tray} when the window is closed`}
          description={`Quit from the ${tray} menu. Disk history and alerts go on while the window is closed.`}
          checked={v.closeToTray}
          disabled={!v.tray}
          onChange={(closeToTray) => set({ closeToTray })}
        />
      </Group>
      <Group title="Start with the system">
        <SwitchRow
          label="Start Moraina when I log in"
          description={
            <>
              {v.tray ? `It starts in the ${tray}, without a window.` : "It starts minimised."} {autostart?.note}
              {autostart?.installed &&
                !autostart.current &&
                " It is set up for another copy of Moraina: turn it off and on to use this one."}
            </>
          }
          checked={!!autostart?.installed}
          disabled={!autostart?.supported || busy === "autostart" || readOnly}
          onChange={(on) => {
            act(
              "autostart",
              () => Integration.SetAutostart(on),
              on ? "Moraina will start when you log in." : "Removed.",
            );
            if (on && !v.tray) {
              void set({ tray: true });
            }
          }}
        />
        {resultFor("autostart")}
      </Group>
      <Group title="Context menu">
        <Row
          label={`“Scan with Moraina” in ${fileManagerName}`}
          description={
            menu?.supported
              ? `${menu.installed ? (menu.current ? "Installed." : "Installed for another copy of Moraina: install again to use this one.") : "Not installed."} ${menu.note ?? ""}`
              : "Not available on this system."
          }
        >
          <span className="flex gap-2">
            <SmallButton
              disabled={!menu?.supported || busy === "menu" || readOnly}
              onClick={() => {
                act(
                  "menu",
                  () => Integration.SetContextMenu(true),
                  "Installed. Right-click a folder or drive to use it.",
                );
              }}
            >
              {menu?.installed ? "Reinstall" : "Install"}
            </SmallButton>
            <SmallButton
              disabled={!menu?.installed || busy === "menu" || readOnly}
              onClick={() => {
                act("menu", () => Integration.SetContextMenu(false), "Removed.");
              }}
            >
              Remove
            </SmallButton>
          </span>
        </Row>
        {menu?.installed && (menu.where ?? []).length > 0 && (
          <ul className="mt-1 space-y-0.5 font-mono text-[11px] text-fg-subtle select-text">
            {(menu.where ?? []).map((w) => (
              <li key={w} className="truncate" title={w}>
                {w}
              </li>
            ))}
          </ul>
        )}
        {resultFor("menu")}
      </Group>
      {platform === "darwin" && status && (
        <CommandLineGroup
          cli={status.commandLine}
          busy={busy === "cli"}
          onInstall={() => {
            act("cli", () => Integration.InstallCommandLine(), "Installed. Open a new terminal window to use them.");
          }}
          onUninstall={() => {
            act("cli", () => Integration.UninstallCommandLine(), "Removed.");
          }}
          result={resultFor("cli")}
        />
      )}
      {platform === "windows" && status?.commandLine.pathChecked && (
        <Group title="Command line">
          <Row
            label="Moraina on the PATH"
            description={
              status.commandLine.onPath ? (
                <>
                  Yes: <Code>moraina D:\</Code> opens Moraina on a folder, <Code>moraina-cli</Code> scans.
                </>
              ) : (
                "No. The installer adds it if “Add Moraina to PATH” is ticked."
              )
            }
          />
        </Group>
      )}
    </>
  );
}

type IntegrationAction = "autostart" | "menu" | "cli";

/** macOS: links moraina and moraina-cli into /usr/local/bin. */
function CommandLineGroup({
  cli,
  busy,
  onInstall,
  onUninstall,
  result,
}: {
  cli: CommandLine;
  busy: boolean;
  onInstall: () => void;
  onUninstall: () => void;
  result: ReactNode;
}) {
  const links = cli.links ?? [];
  const foreign = links.find((l) => l.state === "elsewhere");
  const ours = links.filter((l) => l.state === "installed" || l.state === "other");
  let state: string;
  if (!cli.supported) {
    state = cli.note ?? "Not available.";
  } else if (foreign) {
    state = `${foreign.path} belongs to another program.`;
  } else if (links.length > 0 && links.every((l) => l.state === "installed")) {
    state = "Installed.";
  } else if (ours.length > 0) {
    state = "Installed for another copy of Moraina: install again to use this one.";
  } else {
    state = "Not installed.";
  }
  return (
    <Group title="Command line">
      <Row
        label="Install command-line tools"
        description={
          <>
            Links <Code>moraina</Code> and <Code>moraina-cli</Code> into {cli.dir ?? "/usr/local/bin"} (asks for an
            administrator password). {state}
          </>
        }
      >
        <span className="flex gap-2">
          <SmallButton disabled={!cli.supported || busy || !!foreign} onClick={onInstall}>
            {ours.length > 0 ? "Reinstall" : "Install"}
          </SmallButton>
          <SmallButton disabled={!cli.supported || busy || ours.length === 0} onClick={onUninstall}>
            Uninstall
          </SmallButton>
        </span>
      </Row>
      {links.some((l) => l.points) && (
        <ul className="mt-1 space-y-0.5 font-mono text-[11px] text-fg-subtle select-text">
          {links
            .filter((l) => l.points)
            .map((l) => (
              <li key={l.name} className="truncate" title={`${l.path} → ${l.points ?? ""}`}>
                {l.path} → {l.points}
              </li>
            ))}
        </ul>
      )}
      {result}
    </Group>
  );
}

/** Recording free space and drive health, and the notifications about them. */
function HistorySection({ s, update, platform }: SectionProps & { platform: string }) {
  const v = s.integration;
  const set = (patch: Partial<Settings["integration"]>) =>
    update((cur) => ({ ...cur, integration: { ...cur.integration, ...patch } }));
  const [status, setStatus] = useState<IntegrationStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [drives, setDrives] = useState<Volume[]>([]);
  useEffect(() => {
    Integration.Status().then(setStatus, (e: unknown) => {
      console.error(e);
    });
    Disk.Volumes().then(
      (list) => {
        setDrives((list ?? []).filter((d) => d.available));
      },
      (e: unknown) => {
        console.error(e);
      },
    );
  }, []);
  const tray = platform === "darwin" ? "menu bar" : "tray";

  return (
    <>
      <Group title="Disk history">
        <Row
          label="Record the free space of every drive"
          description={`While Moraina runs${v.tray ? ` (also in the ${tray})` : ""}, for the “Free space over time” chart on the start screen. Drive health (wear, data written, temperature) is recorded with it every 6 hours and kept for five years. Free space is kept for a year, thinned out to hourly after a week and daily after 90 days${status?.historyPath ? `, in ${status.historyPath}` : ""}.`}
        >
          <Segmented
            label="Record the free space"
            value={String(v.historyMinutes)}
            options={[
              [HISTORY_OFF, "Off"],
              ["15", "Every 15 min"],
              ["60", "Hourly"],
            ]}
            onChange={(m) => set({ historyMinutes: Number(m) })}
          />
        </Row>
      </Group>
      <Group title="Alerts">
        <SwitchRow
          label="Notify me when a drive runs low on space"
          description={`Checked every 15 minutes while Moraina runs. Once a day per drive, and again if it drops further. Clicking the notification scans the drive.`}
          checked={v.alerts}
          onChange={(alerts) => set({ alerts })}
        />
        <Row
          label="Low means less free than"
          description="Whichever is smaller: a percentage suits small drives, a fixed size big ones. 0 GB uses the percentage alone."
        >
          <span className="flex items-center gap-3">
            <NumberInput
              label="Percent of the drive"
              value={v.alertPercent}
              min={1}
              max={90}
              suffix="%"
              disabled={!v.alerts}
              onChange={(alertPercent) => set({ alertPercent })}
            />
            <NumberInput
              label="Gigabytes"
              value={v.alertGB}
              min={0}
              max={100000}
              suffix="GB"
              disabled={!v.alerts}
              onChange={(alertGB) => set({ alertGB })}
            />
          </span>
        </Row>
        {v.alerts && drives.length > 0 && <DriveThresholds drives={drives} s={s} set={set} />}
        <SwitchRow
          label="Notify when a drive’s health gets worse"
          description="Checked every 6 hours while Moraina runs: when a drive reports that it is failing, runs out of spare blocks, finds more bad sectors, gets too hot, or passes the wear limit below (then every further 10%). Each change is told once. Clicking “Drive health” on the start screen shows the details."
          checked={v.healthAlerts}
          onChange={(healthAlerts) => set({ healthAlerts })}
        />
        <div className="mt-3 flex items-center gap-3">
          <SmallButton
            disabled={busy}
            onClick={() => {
              setBusy(true);
              setResult(null);
              Integration.TestAlert()
                .then(() => {
                  setResult({
                    ok: true,
                    text: "Sent. If nothing appeared, check the system’s notification settings.",
                  });
                })
                .catch((e: unknown) => {
                  setResult({ ok: false, text: errorText(e) });
                })
                .finally(() => {
                  setBusy(false);
                });
            }}
          >
            Send a test notification
          </SmallButton>
        </div>
        {result && (
          <p role="status" className={`mt-1.5 text-[12px] ${result.ok ? "text-fg-muted" : "text-danger-text"}`}>
            {result.text}
          </p>
        )}
      </Group>
      <HealthLimitsGroup s={s} set={set} />
    </>
  );
}

/** Built-in temperature limits without one of the user's or the drive's, °C (as the backend). */
const TEMP_DEFAULT = { hdd: 50, ssd: 60 } as const;

/**
 * The limits of the drive health verdict and its alerts: when a drive
 * counts as hot or worn, and which changes are notified.
 */
function HealthLimitsGroup({ s, set }: { s: Settings; set: (patch: Partial<Settings["integration"]>) => unknown }) {
  const v = s.integration;
  const lim = v.health;
  const setLim = (patch: Partial<typeof lim>) => {
    void set({ health: { ...lim, ...patch } });
  };
  return (
    <Group title="Drive health limits">
      <Row
        label="Running hot from"
        description={`Automatic uses the drive’s own warning limit if it has one, else ${TEMP_DEFAULT.hdd} °C for hard disks and ${TEMP_DEFAULT.ssd} °C for SSDs. A drive at or above it is marked “Watch”, and notified about when health alerts are on.`}
      >
        <span className="flex flex-col items-end gap-2">
          <TempLimitInput
            label="Hard disks"
            value={lim.tempHDD}
            fallback={TEMP_DEFAULT.hdd}
            onChange={(tempHDD) => {
              setLim({ tempHDD });
            }}
          />
          <TempLimitInput
            label="SSDs"
            value={lim.tempSSD}
            fallback={TEMP_DEFAULT.ssd}
            onChange={(tempSSD) => {
              setLim({ tempSSD });
            }}
          />
        </span>
      </Row>
      <Row
        label="Worn from"
        description="The share of its rated endurance an SSD has used from which it is marked “Watch”, and notified about (then again at every further 10%). At 100% it is marked “Replace soon”."
      >
        <NumberInput
          label="Rated endurance used"
          value={lim.wearPercent}
          min={10}
          max={100}
          suffix="%"
          onChange={(wearPercent) => {
            setLim({ wearPercent });
          }}
        />
      </Row>
      <SwitchRow
        label="Notify about every new bad sector"
        description={
          v.healthAlerts
            ? "Reallocated, pending and uncorrectable sectors and media errors: each rise is told, as bad sectors often come before a failure."
            : "Needs the drive health notifications above."
        }
        checked={lim.newSectors}
        disabled={!v.healthAlerts}
        onChange={(newSectors) => {
          setLim({ newSectors });
        }}
      />
      <SwitchRow
        label="Notify when a drive’s verdict changes"
        description={
          v.healthAlerts
            ? "When a drive goes from “Good” to “Watch” or “Replace soon”, or back. A drive that could not be read does not count as a change."
            : "Needs the drive health notifications above."
        }
        checked={lim.verdictChange}
        disabled={!v.healthAlerts}
        onChange={(verdictChange) => {
          setLim({ verdictChange });
        }}
      />
    </Group>
  );
}

/** A temperature limit: automatic (0), or a number of °C. */
function TempLimitInput({
  label,
  value,
  fallback,
  onChange,
}: {
  label: string;
  value: number;
  fallback: number;
  onChange: (v: number) => unknown;
}) {
  const auto = value === 0;
  const id = useId();
  return (
    <span className="flex items-center gap-3">
      <span className="w-20 text-right text-fg-muted">{label}</span>
      <span className="flex items-center gap-1.5">
        <input
          id={id}
          type="checkbox"
          className="size-4 accent-(--color-accent)"
          checked={auto}
          onChange={(e) => {
            void onChange(e.target.checked ? 0 : fallback);
          }}
        />
        <label htmlFor={id}>Automatic</label>
      </span>
      <NumberInput
        label={`${label}: running hot from`}
        value={auto ? fallback : value}
        min={30}
        max={90}
        suffix="°C"
        disabled={auto}
        onChange={onChange}
      />
    </span>
  );
}

type DriveMode = "default" | "custom" | "off";

/** Per-drive thresholds: the default, one of its own, or no alerts. */
function DriveThresholds({
  drives,
  s,
  set,
}: {
  drives: Volume[];
  s: Settings;
  set: (patch: Partial<Settings["integration"]>) => Promise<Settings | null>;
}) {
  const list = s.integration.drives ?? [];
  const find = (path: string) => list.find((d) => d.path.toLowerCase() === path.toLowerCase());
  const change = (path: string, next: DriveAlert | null) => {
    const rest = list.filter((d) => d.path.toLowerCase() !== path.toLowerCase());
    void set({ drives: next ? [...rest, next] : rest });
  };
  return (
    <div className="mt-2 overflow-hidden rounded-lg border border-line bg-surface">
      {drives.map((d) => {
        const own = find(d.path);
        const mode: DriveMode = !own ? "default" : own.off ? "off" : "custom";
        const name = d.label && d.label !== d.path ? `${d.label} (${d.path.replace(/\\$/, "")})` : d.path;
        return (
          <div key={d.path} className="flex items-center gap-3 border-b border-line px-3 py-2 last:border-b-0">
            <span className="min-w-0 flex-1 truncate" title={`${formatBytes(d.free)} free of ${formatBytes(d.total)}`}>
              <Name text={name} />
            </span>
            {own && mode === "custom" && (
              <span className="flex items-center gap-2">
                <NumberInput
                  label={`Percent for ${d.path}`}
                  value={own.percent}
                  min={1}
                  max={90}
                  suffix="%"
                  onChange={(percent) => {
                    change(d.path, { ...own, percent });
                  }}
                />
                <NumberInput
                  label={`Gigabytes for ${d.path}`}
                  value={own.gb}
                  min={0}
                  max={100000}
                  suffix="GB"
                  onChange={(gb) => {
                    change(d.path, { ...own, gb });
                  }}
                />
              </span>
            )}
            <Segmented<DriveMode>
              label={`Alerts for ${d.path}`}
              value={mode}
              options={[
                ["default", "Default"],
                ["custom", "Custom"],
                ["off", "Off"],
              ]}
              onChange={(m) => {
                if (m === "default") {
                  change(d.path, null);
                } else {
                  change(d.path, {
                    path: d.path,
                    off: m === "off",
                    percent: own?.percent ?? s.integration.alertPercent,
                    gb: own?.gb ?? s.integration.alertGB,
                  });
                }
              }}
            />
          </div>
        );
      })}
    </div>
  );
}

// Building blocks.

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="mb-6">
      <h4 className="mb-2 text-[12px] font-semibold text-fg-muted">{title}</h4>
      {children}
    </section>
  );
}

function Note({ children }: { children: ReactNode }) {
  return (
    <div className="mb-5 flex items-center gap-3 rounded-md border border-line bg-sunken px-3 py-2 text-[12px] text-fg-muted">
      {children}
    </div>
  );
}

function Code({ children }: { children: ReactNode }) {
  return <code className="rounded bg-sunken px-1 font-mono text-[11px] text-fg">{children}</code>;
}

/**
 * A setting with its controls at the right. The row is a group named by its
 * label and described by its description, so a screen reader reads both when
 * focus enters one of the controls.
 */
function Row({ label, description, children }: { label: string; description?: ReactNode; children?: ReactNode }) {
  const id = useId();
  return (
    <div
      role="group"
      aria-labelledby={`${id}-label`}
      aria-describedby={description ? `${id}-desc` : undefined}
      className="flex items-start gap-4 border-b border-line py-3 last:border-b-0"
    >
      <div className="min-w-0 flex-1">
        <div id={`${id}-label`} className="font-medium">
          {label}
        </div>
        {description && (
          <div id={`${id}-desc`} className="mt-0.5 text-[12px] leading-relaxed text-fg-muted">
            {description}
          </div>
        )}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

function SwitchRow({
  label,
  description,
  checked,
  onChange,
  disabled,
}: {
  label: string;
  description?: ReactNode;
  checked: boolean;
  onChange: (v: boolean) => unknown;
  disabled?: boolean;
}) {
  const id = useId();
  return (
    <div className="flex items-start gap-4 border-b border-line py-3 last:border-b-0">
      <div className="min-w-0 flex-1">
        <label htmlFor={id} className="font-medium">
          {label}
        </label>
        {description && (
          <div id={`${id}-desc`} className="mt-0.5 text-[12px] leading-relaxed text-fg-muted">
            {description}
          </div>
        )}
      </div>
      <button
        id={id}
        role="switch"
        aria-checked={checked}
        aria-describedby={description ? `${id}-desc` : undefined}
        disabled={disabled}
        onClick={() => {
          void onChange(!checked);
        }}
        className={`relative mt-0.5 h-5 w-9 shrink-0 rounded-full border transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:opacity-45 ${
          checked ? "border-accent bg-accent" : "border-line-strong bg-sunken"
        }`}
      >
        <span
          aria-hidden
          className={`absolute top-1/2 size-3.5 -translate-y-1/2 rounded-full transition-all ${
            checked ? "left-[18px] bg-on-accent" : "left-[2px] bg-fg-muted"
          }`}
        />
      </button>
    </div>
  );
}

/**
 * A whole number between min and max, saved whenever it is valid. A number
 * out of range is not corrected behind the user's back: it stays as typed,
 * marked invalid, with the range and the value still in use below it.
 */
function NumberInput({
  label,
  value,
  min,
  max,
  suffix,
  disabled,
  onChange,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  suffix?: string;
  disabled?: boolean;
  onChange: (v: number) => unknown;
}) {
  const [text, setText] = useState(String(value));
  const [shown, setShown] = useState(value);
  const errorId = useId();
  if (shown !== value) {
    setShown(value);
    setText(String(value));
  }
  const n = Number(text);
  // A disabled field shows the value in use: there is nothing to correct.
  const valid = !!disabled || (text.trim() !== "" && Number.isInteger(n) && n >= min && n <= max);
  return (
    <span className="inline-flex flex-col items-end">
      <span className="flex items-center gap-2">
        <input
          type="number"
          inputMode="numeric"
          aria-label={label}
          aria-invalid={!valid}
          aria-describedby={valid ? undefined : errorId}
          min={min}
          max={max}
          disabled={disabled}
          value={disabled ? String(value) : text}
          onChange={(e) => {
            setText(e.target.value);
            const v = Number(e.target.value);
            if (e.target.value.trim() !== "" && Number.isInteger(v) && v >= min && v <= max) {
              void onChange(v);
            }
          }}
          className={`tabular h-7 w-16 rounded-md border bg-surface px-2 text-right focus-ring disabled:opacity-50 ${
            valid ? "border-line-strong" : "border-danger"
          }`}
        />
        {suffix && <span className="text-fg-muted">{suffix}</span>}
      </span>
      {!valid && (
        <span id={errorId} className="mt-1 max-w-56 text-right text-[11px] text-danger-text">
          {`A whole number from ${min} to ${max}; ${value} is used meanwhile.`}
        </span>
      )}
    </span>
  );
}

function WorkersInput({ value, onChange }: { value: number; onChange: (v: number) => unknown }) {
  const auto = value === 0;
  const id = useId();
  return (
    <span className="flex items-center gap-3">
      <span className="flex items-center gap-1.5">
        <input
          id={id}
          type="checkbox"
          className="size-4 accent-(--color-accent)"
          checked={auto}
          onChange={(e) => {
            void onChange(e.target.checked ? 0 : 8);
          }}
        />
        <label htmlFor={id}>Automatic</label>
      </span>
      <NumberInput
        label="Folders read in parallel"
        value={auto ? 8 : value}
        min={1}
        max={64}
        disabled={auto}
        onChange={onChange}
      />
    </span>
  );
}

/**
 * An editable list of strings (patterns, paths). An entry the backend drops
 * when it normalizes the settings is reported with `invalid`.
 */
function StringList({
  label,
  placeholder,
  values,
  onChange,
  pick,
  invalid,
  browse = false,
}: {
  label: string;
  placeholder: string;
  values: string[];
  onChange: (list: string[]) => Promise<Settings | null>;
  /** Finds the list in the stored settings. */
  pick: (s: Settings) => string[] | null;
  invalid: string;
  /** Offers "Browse…" to add a folder chosen in the system's folder picker. */
  browse?: boolean;
}) {
  const [text, setText] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const add = (entry = text.trim()) => {
    if (!entry) {
      return;
    }
    // A folder from Browse… leaves what is typed alone.
    const typed = entry === text.trim();
    if (values.includes(entry)) {
      if (typed) {
        setText("");
      }
      return;
    }
    setProblem(null);
    void onChange([...values, entry]).then((stored) => {
      if (!stored) {
        return;
      }
      // Stored entries are cleaned (C:\a\..\b becomes C:\b) and deduplicated:
      // the entry was refused if the list did not grow.
      if ((pick(stored) ?? []).length < values.length + 1) {
        setProblem(invalid);
      } else if (typed) {
        setText("");
      }
    });
  };
  return (
    <div>
      {values.length > 0 && (
        <ul className="mb-2 divide-y divide-line overflow-hidden rounded-lg border border-line bg-surface">
          {values.map((v) => (
            <li key={v} className="flex h-8 items-center gap-2 pr-1 pl-3">
              <span className="min-w-0 flex-1 truncate font-mono text-[12px] select-text" title={displayName(v)}>
                <Name text={v} />
              </span>
              <button
                className="flex size-6 shrink-0 items-center justify-center rounded-md text-fg-subtle focus-ring hover:bg-hover hover:text-danger-text"
                title="Remove"
                aria-label={`Remove ${displayName(v)}`}
                onClick={() => {
                  void onChange(values.filter((x) => x !== v));
                }}
              >
                <X className="size-3.5" />
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="flex gap-2">
        <input
          type="text"
          aria-label={`New ${label.toLowerCase()}`}
          placeholder={placeholder}
          spellCheck={false}
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            setProblem(null);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              add();
            }
          }}
          className="h-7 min-w-0 flex-1 rounded-md border border-line-strong bg-surface px-2 font-mono text-[12px] focus-ring select-text placeholder:text-fg-subtle"
        />
        <SmallButton
          onClick={() => {
            add();
          }}
          disabled={!text.trim()}
        >
          <Plus className="size-3.5" /> Add
        </SmallButton>
        {browse && (
          <SmallButton
            title="Choose a folder to add"
            onClick={() => {
              setProblem(null);
              Disk.PickFolder().then(
                (path) => {
                  add(path);
                },
                (e: unknown) => {
                  setProblem(errorText(e));
                },
              );
            }}
          >
            <FolderOpen className="size-3.5" /> Browse…
          </SmallButton>
        )}
      </div>
      {problem && <p className="mt-1.5 text-[12px] text-danger-text">{problem}</p>}
    </div>
  );
}

function SmallButton({
  children,
  onClick,
  title,
  disabled,
}: {
  children: ReactNode;
  onClick: () => void;
  title?: string;
  disabled?: boolean;
}) {
  return (
    <button
      title={title}
      disabled={disabled}
      onClick={onClick}
      className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md border border-line-strong bg-surface px-2.5 font-medium text-fg focus-ring hover:bg-sunken active:bg-pressed disabled:opacity-45"
    >
      {children}
    </button>
  );
}
