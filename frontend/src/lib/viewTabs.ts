/** About how wide a tab is: padding, icon and gap, then its label (12–13 px text). */
export function tabWidth(label: string, badge: boolean): number {
  return 46 + Math.ceil(label.length * 7.2) + (badge ? 26 : 0);
}

/** How wide the "More" button is. */
export const MORE_WIDTH = 82;

/**
 * Which tabs fit in `available` pixels, with their labels: as many as fit
 * in order, the rest go into a "More" menu (which takes room too). The
 * tab shown always stays out of the menu: if it would not fit, it takes the
 * place of the last tab that does. Returns the indices shown, in order.
 */
export function fitTabs(widths: readonly number[], available: number, active: number): number[] {
  const all = widths.map((_, i) => i);
  const total = widths.reduce((a, b) => a + b, 0);
  if (total <= available) {
    return all;
  }
  const room = available - MORE_WIDTH;
  const shown: number[] = [];
  let used = 0;
  for (const i of all) {
    const w = widths[i] ?? 0;
    if (used + w > room) {
      break;
    }
    shown.push(i);
    used += w;
  }
  if (active >= 0 && !shown.includes(active)) {
    // Make room for the tab shown, dropping tabs from the end.
    const need = widths[active] ?? 0;
    while (shown.length > 0 && used + need > room) {
      const last = shown.pop() ?? 0;
      used -= widths[last] ?? 0;
    }
    shown.push(active);
    shown.sort((a, b) => a - b);
  }
  return shown;
}
