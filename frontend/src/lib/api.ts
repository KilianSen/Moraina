export {
  DiskService as Disk,
  HealthService as Health,
  IntegrationService as Integration,
  UpdateService as Updates,
} from "../../bindings/diskvis";
export type { HealthReport } from "../../bindings/diskvis/models";
export {
  type Attribute as SmartAttribute,
  type Health as HealthData,
  Protocol as HealthProtocol,
  type Sample as HealthSample,
  type Summary as HealthSummary,
} from "../../bindings/diskvis/internal/health/models";
export type { IntegrationStatus, LaunchRequest } from "../../bindings/diskvis/models";
export type { Sample, Series } from "../../bindings/diskvis/internal/history/models";
export type { ScanInfo, StartupInfo, DeniedInfo } from "../../bindings/diskvis/models";
export { type LiveChange, LiveState, type LiveStatus } from "../../bindings/diskvis/models";
export type { CompareInfo, RecentScan } from "../../bindings/diskvis/models";
export type { ExportOptions, InsightsInfo } from "../../bindings/diskvis/models";
export type { Insight, InsightGroup, InsightItem } from "../../bindings/diskvis/internal/scan/models";
export { Kind as Elevation } from "../../bindings/diskvis/internal/elevate/models";
export type { Item, TMNode, FileItem, ExtStat, Progress, Crumb } from "../../bindings/diskvis/internal/scan/models";
export type { CleanupGroup, CleanupItem } from "../../bindings/diskvis/internal/scan/models";
export type { Change, GrowthItem, Origin } from "../../bindings/diskvis/internal/scan/models";
export { type Rule, Safety } from "../../bindings/diskvis/internal/patterns/models";
export type { DiskMapCell, DiskMapCells, DiskMapProgress, DiskMapStatus } from "../../bindings/diskvis/models";
export type {
  Advice,
  CellFile,
  FileFrags,
  Summary as DiskMapSummary,
} from "../../bindings/diskvis/internal/diskmap/models";
export { type Info as DriveInfo, Kind as DriveKind } from "../../bindings/diskvis/internal/drive/models";
import type { Volume } from "../../bindings/diskvis/internal/volumes/models";
export type { Volume };
export {
  AppLaunch,
  DiskmapProgress,
  ScanChanged,
  ScanInsights,
  ScanLive,
  ScanProgress,
  SnapshotsChanged,
  UpdateStatus,
  WindowFilesDropped,
} from "../../bindings/events";

/** Which size the views measure: logical size or size on disk. */
export type Mode = "size" | "alloc";

export const sizeOf = (x: { size: number; alloc: number }, mode: Mode) => (mode === "alloc" ? x.alloc : x.size);

export const isMac = navigator.userAgent.includes("Mac");

/** A drive's name as Explorer shows it: "Local Disk (C:)". */
export function volumeName(v: Volume) {
  return v.label && v.label !== v.path ? `${v.label} (${v.path.replace(/\\$/, "")})` : v.path;
}
