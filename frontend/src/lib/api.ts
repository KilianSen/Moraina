export { DiskService as Disk, IntegrationService as Integration } from "../../bindings/diskvis";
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
export type { Volume } from "../../bindings/diskvis/internal/volumes/models";
export {
  AppLaunch,
  ScanChanged,
  ScanLive,
  ScanProgress,
  SnapshotsChanged,
  WindowFilesDropped,
} from "../../bindings/events";

/** Which size the views measure: logical size or size on disk. */
export type Mode = "size" | "alloc";

export const sizeOf = (x: { size: number; alloc: number }, mode: Mode) => (mode === "alloc" ? x.alloc : x.size);

export const isMac = navigator.userAgent.includes("Mac");
