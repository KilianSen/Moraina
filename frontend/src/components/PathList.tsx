import { useState } from "react";
import { formatCount } from "../lib/format";
import { displayName } from "../lib/display";
import { Name } from "./Name";

/** How many paths are listed before "and N more". */
const LISTED = 6;
/** How many at most once that is expanded. */
const LISTED_ALL = 1000;

/** path below root, as "./a/b"; the full path if it is not below it. */
function relativePath(path: string, root: string): string {
  const base = root.replace(/[\\/]+$/, "");
  const rest = path.slice(base.length);
  if (base && path.startsWith(base) && /^[\\/]/.test(rest)) {
    return `.${rest}`;
  }
  return path;
}

/**
 * Paths in a confirmation: each item's path below the scanned folder, not
 * just its name (a name can look like another: spaces, lookalike letters;
 * its folder tells them apart), with its size or why it is left out. The
 * first few are shown; "and N more" shows the rest.
 */
export function PathList({
  label,
  rows,
  rootPath,
  open = false,
  className = "",
}: {
  label: string;
  rows: { id: number; path: string; note?: string; reason?: string }[];
  rootPath: string;
  /** All of them from the start. */
  open?: boolean;
  className?: string;
}) {
  const [all, setAll] = useState(open);
  const shown = rows.slice(0, all ? LISTED_ALL : LISTED);
  const rest = rows.length - shown.length;
  return (
    <ul
      aria-label={label}
      className={`max-h-48 divide-y divide-line overflow-auto rounded-md border border-line bg-sunken text-fg-muted ${className}`}
    >
      {shown.map((r) => (
        <li key={r.id} className="flex min-h-7 items-center justify-between gap-3 px-2.5 py-1">
          <span className="min-w-0">
            <span className="block font-mono text-[12px] break-all text-fg" title={displayName(r.path)}>
              <Name text={relativePath(r.path, rootPath)} />
            </span>
            {r.reason && <span className="block text-[12px]">{r.reason}</span>}
          </span>
          {r.note && <span className="tabular shrink-0">{r.note}</span>}
        </li>
      ))}
      {rest > 0 && (
        <li className="flex h-7 items-center px-1">
          {all ? (
            <span className="px-1.5 text-fg-subtle">and {formatCount(rest)} more</span>
          ) : (
            <button
              className="h-6 rounded px-1.5 text-accent-text focus-ring hover:bg-hover"
              onClick={() => {
                setAll(true);
              }}
            >
              and {formatCount(rest)} more…
            </button>
          )}
        </li>
      )}
    </ul>
  );
}
