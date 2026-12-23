import { displayParts } from "../lib/display";

/**
 * A name or path from the disk, isolated from the text around it (<bdi>),
 * with characters that are invisible or would reorder it shown as markers
 * (lib/display.ts).
 */
export function Name({ text }: { text: string }) {
  const parts = displayParts(text);
  if (parts.length === 1 && !parts[0]?.marker) {
    return <bdi>{text}</bdi>;
  }
  return (
    <bdi>
      {parts.map((p, i) =>
        p.marker ? (
          <span
            // The parts never change order for one text.
            // eslint-disable-next-line react-x/no-array-index-key
            key={i}
            className="mx-px rounded-sm bg-warn/20 px-0.5 font-mono text-[0.85em] text-warn-text"
            title="A hidden character in this name"
          >
            {p.text}
          </span>
        ) : (
          // eslint-disable-next-line react-x/no-array-index-key
          <span key={i}>{p.text}</span>
        ),
      )}
    </bdi>
  );
}
