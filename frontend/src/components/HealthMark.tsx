import { useState } from "react";
import { VERDICT_LABEL, type VolumeHealth, volumeHealthId, volumeHealthText } from "../lib/health";
import { VERDICT_STYLE } from "../lib/verdictStyle";

/**
 * A drive's health mark in the drive lists (the Drives menu, the drive
 * cards of a new tab): what Drive health says of the drives a volume lies
 * on, and a way there. Calm when the drive is fine (a muted check), plain
 * when it is not: amber for Watch, red for Replace soon, with the word on
 * the cards. Nothing shows for a drive whose health is not known.
 *
 * It is a button of its own beside the row's main action (scanning the
 * drive): clicking it opens Drive health at the drive.
 */
export function HealthMark({
  health,
  name,
  variant,
  onOpen,
  role,
  className = "",
}: {
  /** "menuitem" in a menu. */
  role?: "menuitem";
  health: VolumeHealth;
  /** The volume's name, for the accessible name: "Data (D:)". */
  name: string;
  /** icon: the icon alone (the Drives menu); chip: with the verdict's word when it is not good (the drive cards). */
  variant: "icon" | "chip";
  /** Opens Drive health at the drive's ID. */
  onOpen: (id: string) => void;
  /** Its place: "relative z-[1]" above a stretched button, or absolute. */
  className?: string;
}) {
  const { level } = health;
  const { Icon, chip, text } = VERDICT_STYLE[level];
  // For "read 3 days ago": the time it is shown at is close enough.
  const [now] = useState(() => Math.floor(Date.now() / 1000));
  const words = volumeHealthText(health, now);
  const stale = !!health.drives[0]?.verdict.staleAt;
  const good = level === "good";
  const wordy = variant === "chip" && !good;
  return (
    <button
      type="button"
      role={role}
      data-health={level}
      title={`${words}\nClick for the drive’s health`}
      aria-label={`${name} — ${words}. Show the drive’s health`}
      className={`no-drag inline-flex shrink-0 items-center justify-center rounded-full focus-ring transition-colors ${
        wordy
          ? `h-5 gap-1 border px-1.5 text-[11px] font-semibold whitespace-nowrap hover:brightness-95 dark:hover:brightness-110 ${chip}`
          : `${variant === "chip" ? "size-5" : "size-6"} hover:bg-hover ${good ? "text-fg-subtle hover:text-fg-muted" : text}`
      } ${stale ? "opacity-75" : ""} ${className}`}
      onClick={(e) => {
        e.stopPropagation();
        onOpen(volumeHealthId(health));
      }}
      onAuxClick={(e) => {
        e.stopPropagation();
      }}
    >
      <Icon className={wordy ? "size-3" : "size-3.5"} strokeWidth={good ? 1.75 : 2.25} aria-hidden />
      {wordy && VERDICT_LABEL[level]}
    </button>
  );
}
