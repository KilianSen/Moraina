import { useCallback, useState, type ReactNode } from "react";
import { ClipboardList, FileDown } from "lucide-react";
import type { Mode } from "./api";
import type { MenuItem } from "../components/ContextMenu";
import { ExportDialog, type ExportFormat } from "../components/ExportDialog";

interface Options {
  generation: number;
  mode: Mode;
  /** Reports are made from a finished scan only. */
  finished: boolean;
}

export interface ExportActions {
  /** Opens the export dialog for a folder. */
  open: (id: number, name: string, format?: ExportFormat) => void;
  /** "Export report…" and "Copy tree as text" for a folder's context menu. */
  menuItems: (id: number, name: string) => MenuItem[];
  /** The dialog, to render once. */
  element: ReactNode;
}

const WAIT = "Wait for the scan to finish";

/** The export dialog and its entry points (Scans menu, context menu). */
export function useExport({ generation, mode, finished }: Options): ExportActions {
  const [target, setTarget] = useState<{
    id: number;
    name: string;
    generation: number;
    format?: ExportFormat;
  } | null>(null);

  const open = useCallback(
    (id: number, name: string, format?: ExportFormat) => {
      setTarget({ id, name, generation, format });
    },
    [generation],
  );

  const menuItems = (id: number, name: string): MenuItem[] => [
    {
      label: "Export report…",
      icon: FileDown,
      separatorBefore: true,
      disabled: !finished,
      hint: finished ? undefined : WAIT,
      onSelect: () => {
        open(id, name);
      },
    },
    {
      label: "Copy tree as text…",
      icon: ClipboardList,
      disabled: !finished,
      hint: finished ? undefined : WAIT,
      onSelect: () => {
        open(id, name, "text");
      },
    },
  ];

  const element = target?.generation === generation && (
    <ExportDialog
      key={`${target.id}-${target.format ?? ""}`}
      generation={target.generation}
      id={target.id}
      name={target.name}
      mode={mode}
      initialFormat={target.format}
      onClose={() => {
        setTarget(null);
      }}
    />
  );
  return { open, menuItems, element };
}
