// The experimental chart entry point of the package: the exports that load ECharts. They need the optional `echarts`
// peer dependency, and they can change in a minor version. pickViz is here because it reads the Heatmap module.
export { RenderMetricsApp } from './metrics/RenderMetricsApp';
export type { RenderMetricsAppProps } from './metrics/RenderMetricsApp';
export { isBoundedUnit, pickViz } from './metrics/pickViz';
export { VizPicker, vizLabel } from './metrics/VizPicker';
export type { MetricsResult, ParsedMetrics, VizChoice, VizKind } from './metrics/pickViz';

export { BarChart } from './viz/BarChart';
export { Heatmap, deaccumulateBuckets, isHistogramBuckets } from './viz/Heatmap';
export { TimeSeriesChart } from './viz/TimeSeriesChart';
