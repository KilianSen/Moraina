import type { ReactNode } from "react";
import { onRadioGroupKey } from "../lib/radiogroup";

const SIZES = {
  /** In a dense strip (the treemap's legend). */
  xs: { group: "p-px", radio: "h-[20px] rounded-[5px] px-2 text-[12px]" },
  /** In a toolbar of filters. */
  sm: { group: "p-0.5", radio: "h-[22px] rounded px-2 text-[12px]" },
  md: { group: "p-0.5", radio: "rounded px-2.5 py-0.5" },
};

/**
 * A segmented control: a radio group of a few mutually exclusive options,
 * one Tab stop, the arrow keys (and Home, End) to choose.
 */
export function Segmented<T extends string | number>({
  label,
  value,
  options,
  onChange,
  size = "md",
  className = "",
  disabled = false,
}: {
  label: string;
  value: T;
  /** Each option's value, label and, optionally, tooltip. */
  options: readonly (readonly [T, ReactNode, string?])[];
  onChange: (v: T) => unknown;
  size?: keyof typeof SIZES;
  className?: string;
  /** Shown, but nothing can be chosen (e.g. while a search runs). */
  disabled?: boolean;
}) {
  const s = SIZES[size];
  const values = options.map(([v]) => v);
  // None chosen (a value no option has): the first is the Tab stop.
  const stop = values.includes(value) ? value : values[0];
  return (
    <div
      role="radiogroup"
      aria-label={label}
      aria-disabled={disabled || undefined}
      className={`flex shrink-0 rounded-md border border-line-strong bg-sunken ${s.group} ${disabled ? "opacity-60" : ""} ${className}`}
      onKeyDown={(e) => {
        if (!disabled) {
          onRadioGroupKey(e, values, value, (v) => void onChange(v));
        }
      }}
    >
      {options.map(([v, text, title]) => {
        const on = v === value;
        return (
          <button
            key={v}
            type="button"
            role="radio"
            aria-checked={on}
            tabIndex={v === stop ? 0 : -1}
            title={title}
            disabled={disabled && !on}
            onClick={() => {
              if (!disabled) {
                void onChange(v);
              }
            }}
            className={`${s.radio} font-medium whitespace-nowrap focus-ring transition-colors ${
              on ? "bg-surface text-fg shadow-sm" : "text-fg-muted enabled:hover:text-fg disabled:cursor-not-allowed"
            }`}
          >
            {text}
          </button>
        );
      })}
    </div>
  );
}
