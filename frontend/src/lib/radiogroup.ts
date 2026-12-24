/**
 * Keyboard use of a role="radiogroup" (WAI-ARIA radio group pattern): the
 * arrow keys choose the previous or next option, wrapping around, and Home
 * and End the first and last; focus moves along. Put it on the group's
 * onKeyDown; only the chosen radio has tabIndex 0 (one Tab stop).
 */
export function onRadioGroupKey<T>(
  e: React.KeyboardEvent<HTMLElement>,
  values: readonly T[],
  current: T,
  choose: (v: T) => void,
): void {
  const n = values.length;
  const i = Math.max(0, values.indexOf(current));
  let next: number;
  switch (e.key) {
    case "ArrowRight":
    case "ArrowDown":
      next = (i + 1) % n;
      break;
    case "ArrowLeft":
    case "ArrowUp":
      next = (i - 1 + n) % n;
      break;
    case "Home":
      next = 0;
      break;
    case "End":
      next = n - 1;
      break;
    default:
      return;
  }
  const v = values[next];
  if (v === undefined) {
    return;
  }
  e.preventDefault();
  if (v !== current) {
    choose(v);
  }
  e.currentTarget.querySelectorAll<HTMLElement>("[role='radio']")[next]?.focus();
}
