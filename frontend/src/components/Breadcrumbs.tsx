import { useState } from "react";
import { ChevronRight } from "lucide-react";
import type { Crumb } from "../lib/api";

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
    <nav aria-label="Folder path" className="flex min-w-0 flex-1 items-center overflow-hidden text-[12px]">
      {shown.map((c, i) => {
        if (!c) {
          return null;
        }
        const last = i === shown.length - 1;
        return (
          <span key={c.id} className={`flex min-w-0 items-center ${last ? "max-w-[75%] shrink-0" : "shrink"}`}>
            {i > 0 && <ChevronRight className="mx-0.5 size-3 shrink-0 text-zinc-500" />}
            {collapse && i === 1 && (
              <>
                <button
                  className="shrink-0 rounded px-1 py-0.5 text-zinc-600 hover:bg-zinc-200 dark:text-zinc-400 dark:hover:bg-zinc-800"
                  title={hidden.map((h) => h.name).join(" › ")}
                  aria-label={`Show ${hidden.length} hidden folders`}
                  onClick={() => {
                    setShowAll(true);
                  }}
                >
                  …
                </button>
                <ChevronRight className="mx-0.5 size-3 shrink-0 text-zinc-500" />
              </>
            )}
            <button
              className={`min-w-6 truncate rounded px-1 py-0.5 hover:bg-zinc-200 dark:hover:bg-zinc-800 ${
                last ? "font-semibold text-zinc-900 dark:text-white" : "max-w-40 text-zinc-600 dark:text-zinc-400"
              }`}
              aria-current={last ? "location" : undefined}
              onClick={() => {
                onOpen(c.id);
              }}
              title={c.name}
            >
              <bdi>{c.name}</bdi>
            </button>
          </span>
        );
      })}
    </nav>
  );
}
