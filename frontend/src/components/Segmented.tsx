import { useId, type ReactNode } from "react";
import { motion } from "motion/react";
import { onRadioGroupKey } from "../lib/radiogroup";
import { SPRING_PILL } from "../lib/motion";

const SIZES = {
  /** In a dense strip (the treemap's legend). */
  xs: { group: "p-0.5 rounded-md", radio: "h-[20px] rounded-[5px] px-2 text-[11px]" },
  /** In a toolbar of filters. */
  sm: { group: "p-0.5 rounded-lg", radio: "h-[22px] rounded-[6px] px-2.5 text-[12px]" },
  md: { group: "p-0.5 rounded-lg", radio: "h-[24px] rounded-[6px] px-2.5 text-[12px]" },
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
  const pillId = useId();
  const values = options.map(([v]) => v);
  // None chosen (a value no option has): the first is the Tab stop.
  const stop = values.includes(value) ? value : values[0];
  return (
    <div
      role="radiogroup"
      aria-label={label}
      aria-disabled={disabled || undefined}
      className={`flex shrink-0 bg-sunken ring-1 ring-line/70 ${s.group} ${disabled ? "opacity-60" : ""} ${className}`}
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
            className={`relative ${s.radio} font-medium whitespace-nowrap focus-ring transition-colors ${
              on ? "text-fg" : "text-fg-muted enabled:hover:text-fg disabled:cursor-not-allowed"
            }`}
          >
            {on && (
              <motion.span
                layoutId={pillId}
                aria-hidden
                transition={SPRING_PILL}
                className="absolute inset-0 rounded-[inherit] bg-raised hig-pill"
              />
            )}
            <span className="relative z-10">{text}</span>
          </button>
        );
      })}
    </div>
  );
}
