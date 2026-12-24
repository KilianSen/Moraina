import { useId } from "react";
import { createPortal } from "react-dom";
import { motion } from "motion/react";
import { Keyboard, X } from "lucide-react";
import { MODAL_OVERLAY, useModal } from "../lib/modal";
import { shortcutGroups } from "../lib/shortcuts";
import { SPRING_SHEET } from "../lib/motion";

/**
 * The keyboard shortcuts, in a dialog. Opened with ? or Ctrl+/ (⌘/ on
 * macOS) and from Settings; Escape closes it.
 */
export function ShortcutsDialog({ onClose }: { onClose: () => void }) {
  const titleId = useId();
  const { ref: modalRef, onKeyDown: onModalKey } = useModal({ onClose });
  const groups = shortcutGroups();

  return createPortal(
    <motion.div
      ref={modalRef}
      initial={{ opacity: 0 }}
      animate={{ opacity: 1 }}
      exit={{ opacity: 0 }}
      transition={{ duration: 0.14 }}
      className={`${MODAL_OVERLAY} flex items-center justify-center bg-black/25 p-6 backdrop-blur-[2px] dark:bg-black/45`}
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
        initial={{ opacity: 0, scale: 0.96, y: 8 }}
        animate={{ opacity: 1, scale: 1, y: 0 }}
        exit={{ opacity: 0, scale: 0.97, y: 4 }}
        transition={SPRING_SHEET}
        className="flex max-h-full w-full max-w-2xl flex-col overflow-hidden rounded-2xl border border-line/80 bg-raised/92 shadow-[0_24px_64px_rgb(0_0_0/0.3)] backdrop-blur-2xl"
      >
        <header className="flex shrink-0 items-center gap-2 border-b border-line px-5 py-3">
          <Keyboard className="size-4 text-fg-muted" aria-hidden />
          <h2 id={titleId} className="flex-1 text-[15px] font-semibold">
            Keyboard shortcuts
          </h2>
          <button
            className="flex size-7 items-center justify-center rounded-md text-fg-muted focus-ring hover:bg-hover hover:text-fg active:bg-pressed"
            title="Close (Esc)"
            aria-label="Close"
            onClick={onClose}
          >
            <X className="size-4" />
          </button>
        </header>
        <div
          tabIndex={0}
          role="region"
          aria-label="Shortcuts list"
          className="min-h-0 overflow-y-auto px-5 py-4 focus-ring"
        >
          <div className="grid gap-x-8 gap-y-5 md:grid-cols-2">
            {groups.map((g) => (
              <section key={g.title} aria-label={g.title}>
                <h3 className="mb-1.5 text-[12px] font-semibold text-fg-muted">{g.title}</h3>
                <dl className="divide-y divide-line">
                  {g.items.map((it) => (
                    <div key={it.does} className="flex items-baseline justify-between gap-4 py-1.5">
                      <dt className="min-w-28 flex-1 text-[12px] text-fg">{it.does}</dt>
                      <dd className="flex max-w-[60%] flex-wrap justify-end gap-1">
                        {it.keys.map((k, i) => (
                          <span key={k} className="inline-flex items-center gap-1 whitespace-nowrap">
                            {i > 0 && <span className="text-[11px] text-fg-subtle">or</span>}
                            <kbd className="rounded-md border border-line-strong/80 bg-sunken px-1.5 font-mono text-[11px] leading-5 text-fg">
                              {k}
                            </kbd>
                          </span>
                        ))}
                      </dd>
                    </div>
                  ))}
                </dl>
              </section>
            ))}
          </div>
        </div>
      </motion.div>
    </motion.div>,
    document.body,
  );
}
