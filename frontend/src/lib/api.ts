export {
  DiskService as Disk,
  HealthService as Health,
  IntegrationService as Integration,
  UpdateService as Updates,
} from "../../bindings/moraina/internal/app";
export type { DriveVerdict, HealthReport } from "../../bindings/moraina/internal/app/models";
export {
  type Attribute as SmartAttribute,
  type Health as HealthData,
  Protocol as HealthProtocol,
  type Sample as HealthSample,
  type Summary as HealthSummary,
  type Verdict as HealthVerdict,
  type Reason as VerdictReason,
  VerdictLevel,
  type SelfTestEntry,
  SelfTestKind,
  SelfTestResult,
  type SelfTestStatus,
  type Trends as HealthTrendsData,
  type Forecast as WearForecast,
  type ETA as WearETA,
  type TrendWarning,
} from "../../bindings/moraina/internal/health/models";
export type { IntegrationStatus, LaunchRequest } from "../../bindings/moraina/internal/app/models";
export type { Sample, Series } from "../../bindings/moraina/internal/history/models";
export type { ScanInfo, StartupInfo, DeniedInfo } from "../../bindings/moraina/internal/app/models";
export { type LiveChange, LiveState, type LiveStatus } from "../../bindings/moraina/internal/app/models";
export type { CompareInfo, RecentScan } from "../../bindings/moraina/internal/app/models";
export type { ExportOptions, InsightsInfo } from "../../bindings/moraina/internal/app/models";
export type { Insight, InsightGroup, InsightItem } from "../../bindings/moraina/internal/scan/models";
export { Kind as Elevation } from "../../bindings/moraina/internal/elevate/models";
export type { Item, TMNode, FileItem, ExtStat, Progress, Crumb } from "../../bindings/moraina/internal/scan/models";
export type { CleanupGroup, CleanupItem } from "../../bindings/moraina/internal/scan/models";
export type { Change, GrowthItem, Origin } from "../../bindings/moraina/internal/scan/models";
export { type Rule, Safety } from "../../bindings/moraina/internal/patterns/models";
export type {
  DiskMapCell,
  DiskMapCells,
  DiskMapProgress,
  DiskMapStatus,
} from "../../bindings/moraina/internal/app/models";
export type {
  Advice,
  CellFile,
  FileFrags,
  Summary as DiskMapSummary,
} from "../../bindings/moraina/internal/diskmap/models";
export { type Info as DriveInfo, Kind as DriveKind } from "../../bindings/moraina/internal/drive/models";
import type { Volume } from "../../bindings/moraina/internal/volumes/models";
export type { Volume };
export {
  AppLaunch,
  DiskmapProgress,
  HealthChanged,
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

export { isMac } from "./platform";

/** A drive's name as Explorer shows it: "Local Disk (C:)". */
export function volumeName(v: Volume) {
  return v.label && v.label !== v.path ? `${v.label} (${v.path.replace(/\\$/, "")})` : v.path;
}
