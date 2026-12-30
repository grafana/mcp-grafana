import manifest from '@grafana/viz-renderer/artifacts/renderer.manifest.json';
import type { RenderState } from '@grafana/viz-renderer/standalone';
import type { VizArgs, VizSpec } from './vizSpec';

/** The debug report of state.47 (schemas/debug-report.schema.json). */
export type VizDebugReport = {
  renderer: { version: string; sha256: string; contractVersion: string };
  hostInfo: object;
  hostCapabilities: object;
  args: VizArgs | Record<string, never>;
  state: RenderState | null;
  spec: object | null;
  dataValues: boolean;
  entries: string[];
};

type Field = { name?: unknown; type?: unknown; labels?: unknown };
type Frame = { schema?: { refId?: unknown; fields?: Field[] }; data?: { values?: unknown[] } };

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/** A frame with no values: its refId, and the name, type, labels and number of values of each field (state.48). */
function frameShape(frame: Frame) {
  if (!isObject(frame) || !isObject(frame.schema) || !Array.isArray(frame.schema.fields)) throw new Error('frame');
  const values = Array.isArray(frame.data?.values) ? frame.data.values : [];
  return {
    ...(typeof frame.schema.refId === 'string' && { refId: frame.schema.refId }),
    fields: frame.schema.fields.map((field, i) => {
      if (!isObject(field)) throw new Error('field');
      const column = values[i];
      return {
        name: field.name,
        type: field.type,
        ...(isObject(field.labels) && { labels: field.labels }),
        valueCount: Array.isArray(column) ? column.length : 0,
      };
    }),
  };
}

/** The spec with no values of the fields (state.48). If the App cannot read the frames, the spec has no data. */
export function specWithoutValues(spec: VizSpec): object {
  const { data, ...rest } = spec as VizSpec & { data?: unknown };
  try {
    if (!isObject(data) || !isObject(data.results)) throw new Error('results');
    const results = Object.fromEntries(
      Object.entries(data.results).map(([refId, result]) => {
        if (!isObject(result)) throw new Error('result');
        const frames = result.frames;
        if (frames === undefined) return [refId, result];
        if (!Array.isArray(frames)) throw new Error('frames');
        return [refId, { ...result, frames: frames.map((f) => frameShape(f as Frame)) }];
      }),
    );
    return { ...rest, data: { ...data, results } };
  } catch {
    return rest;
  }
}

/** The debug report (state.47). With dataValues false, the spec has no values (state.48, state.49). */
export function buildVizDebugReport(parts: {
  hostInfo?: object;
  hostCapabilities?: object;
  args?: VizArgs;
  state?: RenderState;
  spec?: VizSpec;
  dataValues: boolean;
  entries: string[];
}): VizDebugReport {
  const { spec, dataValues } = parts;
  let reportSpec: VizDebugReport["spec"] = null;
  if (spec) {
    reportSpec = dataValues ? spec : specWithoutValues(spec);
  }
  return {
    renderer: { version: manifest.version, sha256: __VIZ_RENDERER_SHA256__, contractVersion: manifest.contractVersion },
    hostInfo: parts.hostInfo ?? {},
    hostCapabilities: parts.hostCapabilities ?? {},
    args: parts.args ?? {},
    state: parts.state ?? null,
    spec: reportSpec,
    dataValues,
    entries: parts.entries,
  };
}

/** The file of the download (state.51). */
export const DEBUG_REPORT_URI = 'file:///grafana-chart-debug-report.json';
