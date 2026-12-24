import { useEffect, useRef, useState, type ReactNode } from "react";
import { motion } from "motion/react";
import { ChevronDown, type LucideIcon } from "lucide-react";
import { useSize } from "../lib/hooks";
import { fitTabs, tabWidth } from "../lib/viewTabs";
import { POPOVER_TRANSITION, SPRING_PILL } from "../lib/motion";

/** A view of the right-hand panel, as its tab shows it. */
export interface ViewTab<T extends string> {
  id: T;
  label: string;
  icon: LucideIcon;
  /** A count after the label (Patterns: how many were found), or a marker. */
  badge?: ReactNode;
  /** Its keyboard shortcut as written (Alt+1, ⌥1), for the tooltip. */
  shortcut?: string;
}

/**
 * The right-hand panel's views: labelled tabs, and those that do not fit in
 * a "More" menu, so no view is reduced to an unlabelled icon. Arrow keys
 * move between all of them (a view in the menu comes out of it when
 * chosen).
 */
export function ViewTabs<T extends string>({
  tabs,
  active,
  onChoose,
  idPrefix,
}: {
  tabs: ViewTab<T>[];
  active: T;
  onChoose: (id: T) => void;
  /** Unique per scan tab: the ids of the tabs and their panel. */
  idPrefix: string;
}) {
  const [boxRef, { width }] = useSize<HTMLDivElement>();
  const activeIndex = tabs.findIndex((t) => t.id === active);
  const shownIdx =
    width > 0
      ? fitTabs(
          tabs.map((t) => tabWidth(t.label, t.badge !== undefined)),
          width,
          activeIndex,
        )
      : tabs.map((_, i) => i);
  const shown = shownIdx.map((i) => tabs[i]).filter((t): t is ViewTab<T> => !!t);
  const more = tabs.filter((_, i) => !shownIdx.includes(i));

  const choose = (id: T, focus: boolean) => {
    onChoose(id);
    if (focus) {
      // The tab may only now come out of the menu: focus it once drawn.
      window.setTimeout(() => {
        document.getElementById(`${idPrefix}tab-${id}`)?.focus();
      }, 0);
    }
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    const ids = tabs.map((t) => t.id);
    const i = ids.indexOf(active);
    const next =
      e.key === "ArrowRight"
        ? ids[(i + 1) % ids.length]
        : e.key === "ArrowLeft"
          ? ids[(i - 1 + ids.length) % ids.length]
          : e.key === "Home"
            ? ids[0]
            : e.key === "End"
              ? ids[ids.length - 1]
              : undefined;
    if (next) {
      e.preventDefault();
      choose(next, true);
    }
  };

  return (
    <div ref={boxRef} className="flex h-10 min-w-0 shrink-0 items-stretch border-b border-line/70 bg-surface px-2.5">
      <div role="tablist" aria-label="Views" className="flex min-w-0 gap-1" onKeyDown={onKeyDown}>
        {shown.map(({ id, label, icon: Icon, badge, shortcut }) => {
          const isActive = active === id;
          return (
            <button
              key={id}
              id={`${idPrefix}tab-${id}`}
              title={shortcut ? `${label} (${shortcut})` : undefined}
              role="tab"
              aria-selected={isActive}
              aria-controls={`${idPrefix}tabpanel`}
              tabIndex={isActive ? 0 : -1}
              onClick={() => {
                choose(id, false);
              }}
              className={`relative flex h-full shrink-0 items-center gap-1.5 px-2.5 text-[12px] font-medium whitespace-nowrap focus-ring transition-colors ${
                isActive ? "text-fg" : "text-fg-muted hover:text-fg"
              }`}
            >
              <Icon className={`size-3.5 shrink-0 ${isActive ? "text-fg" : "text-fg-subtle"}`} aria-hidden />
              <span>{label}</span>
              {badge}
              {isActive && (
                <motion.span
                  layoutId={`${idPrefix}view-underline`}
                  aria-hidden
                  transition={SPRING_PILL}
                  className="absolute inset-x-1.5 bottom-0 h-[1.5px] rounded-full bg-fg"
                />
              )}
            </button>
          );
        })}
      </div>
      {more.length > 0 && (
        <MoreMenu
          tabs={more}
          onChoose={(id) => {
            choose(id, true);
          }}
        />
      )}
    </div>
  );
}

function MoreMenu<T extends string>({ tabs, onChoose }: { tabs: ViewTab<T>[]; onChoose: (id: T) => void }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) {
      return;
    }
    const close = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    window.addEventListener("mousedown", close);
    ref.current?.querySelector<HTMLElement>("[role='menuitem']")?.focus();
    return () => {
      window.removeEventListener("mousedown", close);
    };
  }, [open]);
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (!open) {
      return;
    }
    const items = [...(ref.current?.querySelectorAll<HTMLElement>("[role='menuitem']") ?? [])];
    const i = items.indexOf(document.activeElement as HTMLElement);
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
      ref.current?.querySelector("button")?.focus();
    } else if (e.key === "Tab") {
      setOpen(false);
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      items[(i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus();
    }
  };
  return (
    <div ref={ref} className="relative shrink-0" onKeyDown={onKeyDown}>
      <button
        className="ml-1 flex h-full items-center gap-1 px-2 text-[12px] font-medium whitespace-nowrap text-fg-muted focus-ring hover:text-fg"
        aria-haspopup="menu"
        aria-expanded={open}
        title={tabs.map((t) => t.label).join(", ")}
        onClick={() => {
          setOpen(!open);
        }}
      >
        More <ChevronDown className="size-3.5 opacity-70" aria-hidden />
      </button>
      {open && (
        <motion.div
          role="menu"
          aria-label="More views"
          initial={{ opacity: 0, y: -4, scale: 0.98 }}
          animate={{ opacity: 1, y: 0, scale: 1 }}
          transition={POPOVER_TRANSITION}
          className="absolute top-9 right-0 z-20 w-52 origin-top-right rounded-xl border border-line/80 bg-raised/88 p-1 shadow-xl backdrop-blur-xl"
        >
          {tabs.map(({ id, label, icon: Icon, badge }) => (
            <button
              key={id}
              role="menuitem"
              className="flex h-8 w-full items-center gap-2 rounded-md px-2.5 text-left outline-none hover:bg-hover focus-visible:bg-hover focus-visible:shadow-[inset_0_0_0_2px_var(--color-accent)]"
              onClick={() => {
                setOpen(false);
                onChoose(id);
              }}
            >
              <Icon className="size-4 shrink-0 text-fg-muted" aria-hidden />
              <span className="flex-1">{label}</span>
              {badge}
            </button>
          ))}
        </motion.div>
      )}
    </div>
  );
}
