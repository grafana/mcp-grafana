// The experimental entry point of the package: the trace view and the parts of the visualization library that need
// no chart engine. These exports can change in a minor version. This entry must not import ECharts: the library build
// fails if it does (entryPoints.config.ts). The exports that need ECharts are in experimental-charts.ts.
export { RenderTraceApp } from './trace/RenderTraceApp';
export type { RenderTraceAppProps } from './trace/RenderTraceApp';
export type { TraceViewResult, TraceSpan, TraceEvent } from './trace/types';

export { Bullet, BulletGroup, thresholdBands } from './viz/Bullet';
export { Stat, StatGroup } from './viz/Stat';
export { Table } from './viz/Table';
export { display, formatValue, inferUnit, resolveThresholdColor } from './viz/format';
export type { DisplayValue, Threshold, Unit } from './viz/format';
export { sparklinePath } from './viz/sparkline';
export {
  grafanaEChartsTheme,
  readThemeColors,
  SEQUENTIAL_PALETTE,
  SERIES_PALETTE,
  seriesColor,
  trackColor,
  withAlpha,
} from './viz/theme';
export type { ThemeColors } from './viz/theme';
export { commonMetricName, latestValue, seriesName, shortSeriesNames } from './viz/types';
export type { MetricPoint, MetricSeries } from './viz/types';
