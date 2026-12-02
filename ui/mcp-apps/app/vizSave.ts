import { withType } from './vizRefresh';
import type { VizArgs, VizResult } from './vizSpec';

// A save of the chart to a dashboard (viz-contract 9-save.md, save.46 to save.58).

/** The dashboard that gets the panel (save.30): one that exists, or a new one in a folder or the root folder. */
export type SaveTarget = { dashboardUid: string } | { title: string; folderUid?: string };

/** The structured content of a save_chart result (save.42 to save.44). */
export type SaveResult = {
  dashboard: { uid: string; title: string; url?: string };
  panel: { id: number; type: string };
  dropped: string[];
};

/** A dashboard or a folder of a search, for the form of a save (save.47). */
export type SaveSearchHit = { uid: string; title: string; folderTitle?: string };

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/** The Save control shows only for a result whose save is available (save.58). */
export const canSave = (result: VizResult | undefined) => result?.save?.available === true;

/** The arguments of save_chart: the target, and the last tool arguments with the chart on screen as type (save.48). */
export function saveChartArgs(args: VizArgs, chart: string, target: SaveTarget): Record<string, unknown> {
  return { ...target, chart: withType(args, chart) };
}

/** Reads the structured content of save_chart, or gives undefined if it does not have the shape of a result. */
export function parseSaveResult(payload: unknown): SaveResult | undefined {
  if (!isObject(payload) || !isObject(payload.dashboard) || !isObject(payload.panel)) return undefined;
  const { dashboard, dropped } = payload;
  if (typeof dashboard.uid !== 'string' || typeof dashboard.title !== 'string') return undefined;
  if (!Array.isArray(dropped) || !dropped.every((path) => typeof path === 'string')) return undefined;
  return payload as SaveResult;
}

/**
 * The hits of search_dashboards or search_folders. A dashboard search also gives folders, so `kind` keeps one type of
 * hit; a hit with no type counts as the kind of the search.
 */
export function parseSearchHits(payload: unknown, kind: 'dashboard' | 'folder'): SaveSearchHit[] | undefined {
  if (!isObject(payload) || !Array.isArray(payload.dashboards)) return undefined;
  const type = kind === 'dashboard' ? 'dash-db' : 'dash-folder';
  return payload.dashboards
    .filter((hit): hit is Record<string, unknown> => isObject(hit) && typeof hit.uid === 'string' && !!hit.uid)
    .filter((hit) => hit.type === undefined || hit.type === type)
    .map((hit) => ({
      uid: hit.uid as string,
      title: typeof hit.title === 'string' && hit.title ? hit.title : (hit.uid as string),
      ...(typeof hit.folderTitle === 'string' && hit.folderTitle ? { folderTitle: hit.folderTitle } : {}),
    }));
}
