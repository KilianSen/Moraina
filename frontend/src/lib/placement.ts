/** Where floating readouts go: tooltips next to the cursor, legends that do not fit. */

/**
 * A tooltip's top-left corner next to the cursor (x, y) inside a box of
 * boxW×boxH: below and right of it, flipped to the left or above where it
 * would leave the box, and kept `margin` inside it when even that does not fit.
 */
export function tooltipPosition(
  x: number,
  y: number,
  tipW: number,
  tipH: number,
  boxW: number,
  boxH: number,
  offset = 16,
  margin = 4,
): { left: number; top: number } {
  const left = x + offset + tipW > boxW - margin ? x - offset - tipW : x + offset;
  const top = y + offset + tipH > boxH - margin ? y - offset - tipH : y + offset;
  return {
    left: Math.max(margin, Math.min(left, boxW - margin - tipW)),
    top: Math.max(margin, Math.min(top, boxH - margin - tipH)),
  };
}

/**
 * A chart readout's left edge for the point at px: right of the point on the
 * left two thirds of the plot, left of it on the right third (so it never
 * covers the point), inside [minLeft, width - tipW].
 */
export function chartTipLeft(px: number, width: number, minLeft: number, tipW: number, offset = 12): number {
  const flip = px > minLeft + ((width - minLeft) * 2) / 3 || px + offset + tipW > width;
  const left = flip ? px - offset - tipW : px + offset;
  return Math.max(minLeft, Math.min(left, width - tipW));
}

/**
 * How many items of the given widths fit in `available` pixels with `gap`
 * between them, leaving room for a "+N more" of width moreW when not all do.
 */
export function fitCount(widths: readonly number[], gap: number, available: number, moreW: number): number {
  let used = 0;
  const total = widths.reduce((s, w) => s + w, 0) + gap * Math.max(0, widths.length - 1);
  if (total <= available) {
    return widths.length;
  }
  let n = 0;
  for (const w of widths) {
    const next = used + (n > 0 ? gap : 0) + w;
    if (next + gap + moreW > available) {
      break;
    }
    used = next;
    n++;
  }
  return n;
}
