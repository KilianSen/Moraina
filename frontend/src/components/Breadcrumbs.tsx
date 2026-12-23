import { useState } from "react";
import { ChevronRight } from "lucide-react";
import type { Crumb } from "../lib/api";
import { Name } from "./Name";
import { displayName } from "../lib/display";

/** Crumbs past this many collapse their middle into "…". */
const MAX_SHOWN = 4;

/**
 * The path from the scanned folder to the focused one. The focused folder
 * always stays visible: in deep folders the middle collapses into "…", and
 * the remaining ancestors shrink before it does.
 */
export function Breadcrumbs({ crumbs, onOpen }: { crumbs: Crumb[]; onOpen: (id: number) => void }) {
  const [showAll, setShowAll] = useState(false);
  const collapse = !showAll && crumbs.length > MAX_SHOWN;
  const hidden = collapse ? crumbs.slice(1, crumbs.length - 2) : [];
  const shown = collapse ? [crumbs[0], ...crumbs.slice(-2)] : crumbs;

  return (
    <nav aria-label="Folder path" className="flex min-w-0 flex-1 items-center overflow-hidden">
      {shown.map((c, i) => {
        if (!c) {
          return null;
        }
        const last = i === shown.length - 1;
        return (
          <span key={c.id} className={`flex min-w-0 items-center ${last ? "max-w-[75%] shrink-0" : "shrink"}`}>
            {i > 0 && <ChevronRight className="size-3.5 shrink-0 text-fg-subtle" />}
            {collapse && i === 1 && (
              <>
                <button
                  className="shrink-0 rounded-md px-1.5 py-1 text-fg-muted focus-ring hover:bg-hover hover:text-fg"
                  title={hidden.map((h) => displayName(h.name)).join(" › ")}
                  aria-label={`Show ${hidden.length} hidden folders`}
                  onClick={() => {
                    setShowAll(true);
                  }}
                >
                  …
                </button>
                <ChevronRight className="size-3.5 shrink-0 text-fg-subtle" />
              </>
            )}
            <button
              className={`min-w-6 truncate rounded-md px-1.5 py-1 focus-ring hover:bg-hover ${
                last ? "font-semibold text-fg" : "max-w-40 text-fg-muted hover:text-fg"
              }`}
              aria-current={last ? "location" : undefined}
              onClick={() => {
                onOpen(c.id);
              }}
              title={displayName(c.name)}
            >
              <Name text={c.name} />
            </button>
          </span>
        );
      })}
    </nav>
  );
}
