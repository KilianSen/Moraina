import type { LucideIcon } from "lucide-react";

/** A quiet placeholder for a view with nothing to show. */
export function EmptyState({ icon: Icon, title, hint }: { icon: LucideIcon; title: string; hint?: string }) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-2 p-6 text-center">
      <div className="flex size-10 items-center justify-center rounded-full bg-sunken text-fg-subtle">
        <Icon className="size-5" strokeWidth={1.75} />
      </div>
      <div className="font-medium text-fg-muted">{title}</div>
      {hint && <div className="max-w-xs text-[12px] text-fg-subtle">{hint}</div>}
    </div>
  );
}
