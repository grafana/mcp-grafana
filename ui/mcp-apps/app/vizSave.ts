import constants from '@grafana/viz-contract/registry/constants.json';
import registry from '@grafana/viz-contract/registry/messages.json';
import type { App } from '@modelcontextprotocol/ext-apps';

import { extractToolPayload } from './parsePrometheusResult';
import { forChart, toolError } from './vizRefresh';
import { chartQueries, type VizArgs, type VizResult } from './vizSpec';

// A save of the chart to a dashboard (viz-contract 9-save.md, save.46 to save.58).

/**
 * What gets the panel (save.30): a dashboard that exists, a new one in a folder or the root folder, a notebook that
 * exists, or a new notebook.
 */
export type SaveTarget =
  | { dashboardUid: string }
  | { title: string; folderUid?: string }
  | { notebookUid: string }
  | { notebookTitle: string };

/** Where a save goes. */
export type SaveKind = 'dashboard' | 'notebook';

type SavedTarget = { uid: string; title: string; url?: string };

/** The structured content of a save_chart result (save.42 to save.44): a dashboard or a notebook got the panel. */
export type SaveResult = {
  dashboard?: SavedTarget;
  notebook?: SavedTarget;
  panel: { id: number; type: string };
  dropped: string[];
};

/** The kind and the dashboard or notebook of a saved panel. */
export const savedTarget = (saved: SaveResult): { kind: SaveKind; target: SavedTarget } =>
  saved.notebook ? { kind: 'notebook', target: saved.notebook } : { kind: 'dashboard', target: saved.dashboard! };

/**
 * The state of the saves of one chart. `saving`: a call waits for the Host (save.49). `saved`: the last saved panel,
 * with `defaults` when it was saved with no options after invalid-options (save.51). `error`: the message of the last
 * save that failed, or whose wait ended with no answer (save.52, save.53, save.56). `chat`: after a JSON-RPC error, the
 * text that sends the save to the chat, if it is not too long (save.54, save.55). A late result can come while a newer
 * save waits, so `saved` and `saving` can both be set.
 */
export type SaveState = { saving: boolean; saved?: SaveResult; defaults?: boolean; error?: string; chat?: string };

type CallResult = Awaited<ReturnType<App['callServerTool']>>;
/** The answer to one call of save_chart: a result, or `refused` for a JSON-RPC error (save.53). */
type SaveAnswer = CallResult | { refused: true };

const SAVE_FAILED = 'The App could not save the chart. Ask in the chat to save it.';
const saveUnreadable = (kind: SaveKind) =>
  `The App cannot read the result of the save. Check the ${kind} before you save again.`;
const saveNoAnswer = (kind: SaveKind) =>
  `The App got no answer to the save, so the chart can be saved or not. Check the ${kind}: another save can add a ` +
  'second panel.';
const argsKind = (args: Record<string, unknown>): SaveKind =>
  'notebookUid' in args || 'notebookTitle' in args ? 'notebook' : 'dashboard';

/** A dashboard, folder or notebook of a search, for the form of a save (save.47). */
export type SaveSearchHit = { uid: string; title: string; folderTitle?: string };

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/**
 * The targets the user can save the result to (save.58). A Source that gives only `available` knows only dashboards.
 */
export function saveKinds(result: VizResult | undefined): SaveKind[] {
  const save = result?.save;
  if (save?.available !== true) return [];
  if (save.dashboard === undefined && save.notebook === undefined) return ['dashboard'];
  return (['dashboard', 'notebook'] as const).filter((kind) => save[kind] === true);
}

/**
 * The arguments of save_chart: the target, and the last tool arguments with the chart on screen as type, and with
 * the queries of that chart (save.48, tool.86).
 */
export function saveChartArgs(args: VizArgs, result: VizResult, chart: string, target: SaveTarget): Record<string, unknown> {
  return { ...target, chart: { ...forChart(args, chart), queries: chartQueries(args, result, chart) } };
}

const SAVE_CHAT_PATTERN = registry.messages.find((m) => m.code === 'save-chart')!.message;

/**
 * The text that sends a save to the chat (save.54): the save-chart pattern with the arguments of the refused call as
 * JSON with no white space. Undefined when it is longer than maxSaveMessageChars, in code points (save.55).
 */
export function saveChatText(args: Record<string, unknown>): string | undefined {
  // A function, so a `$` of the arguments stays as it is.
  const text = SAVE_CHAT_PATTERN.replace('<arguments>', () => JSON.stringify(args));
  return [...text].length > constants.maxSaveMessageChars.value ? undefined : text;
}

/** The arguments of the second call after invalid-options: a chart with no preset, no options and no fieldConfig (save.51, save.83). */
export function saveRetryArgs(args: Record<string, unknown>): Record<string, unknown> {
  const { preset: _preset, options: _options, fieldConfig: _fieldConfig, ...chart } = args.chart as Record<string, unknown>;
  return { ...args, chart };
}

/** Reads the structured content of save_chart, or gives undefined if it does not have the shape of a result. */
export function parseSaveResult(payload: unknown): SaveResult | undefined {
  if (!isObject(payload) || !isObject(payload.panel)) return undefined;
  const target = isObject(payload.notebook) ? payload.notebook : payload.dashboard;
  const { dropped } = payload;
  if (!isObject(target) || typeof target.uid !== 'string' || typeof target.title !== 'string') return undefined;
  if (!Array.isArray(dropped) || !dropped.every((path) => typeof path === 'string')) return undefined;
  return payload as SaveResult;
}

/** The kinds of a search in the form of a save. */
export type SaveSearchKind = 'dashboard' | 'folder' | 'notebook';

/**
 * The hits of search_dashboards, search_folders, search_notebooks (a list) or list_notebooks. A dashboard search also
 * gives folders, so `kind` keeps one type of hit; a hit with no type counts as the kind of the search.
 */
export function parseSearchHits(payload: unknown, kind: SaveSearchKind): SaveSearchHit[] | undefined {
  if (kind === 'notebook') {
    let notebooks: unknown;
    if (Array.isArray(payload)) {
      notebooks = payload;
    } else if (isObject(payload)) {
      notebooks = payload.notebooks;
    }
    if (!Array.isArray(notebooks)) return undefined;
    return notebooks
      .filter((hit): hit is Record<string, unknown> => isObject(hit) && typeof hit.uid === 'string' && !!hit.uid)
      .map((hit) => ({ uid: hit.uid as string, title: typeof hit.title === 'string' && hit.title ? hit.title : (hit.uid as string) }));
  }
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

/** The saved panel of an answer, or undefined for an error or a result that the App cannot read. */
function savedPanel(answer: SaveAnswer): SaveResult | undefined {
  return 'refused' in answer || answer.isError ? undefined : parseSaveResult(extractToolPayload(answer).payload);
}

/**
 * One call of save_chart, with a wait of `timeoutMs` at most (save.56). Gives the answer, or undefined when the wait
 * ends first. An answer that comes after that goes to `late`.
 */
function callSave(
  call: (args: Record<string, unknown>) => Promise<CallResult>,
  args: Record<string, unknown>,
  timeoutMs: number,
  late: (answer: SaveAnswer) => void,
): Promise<SaveAnswer | undefined> {
  return new Promise((resolve) => {
    let waiting = true;
    const timer = setTimeout(() => {
      waiting = false;
      resolve(undefined);
    }, timeoutMs);
    const answer = (value: SaveAnswer) => {
      if (!waiting) return late(value);
      clearTimeout(timer);
      resolve(value);
    };
    call(args).then(answer, () => answer({ refused: true }));
  });
}

/**
 * Runs a save with the arguments of save_chart (save.48). After invalid-options, it calls once more with no options
 * (save.51): a newer Renderer can rename or remove an option. Gives the saved panel, or the message to show (save.52,
 * save.53, save.56). `late` gets the saved panel of an answer that comes after its wait; a late error does nothing.
 * `stale` stops before the second call.
 */
export async function runVizSave(
  call: (args: Record<string, unknown>) => Promise<CallResult>,
  args: Record<string, unknown>,
  {
    timeoutMs,
    stale,
    late,
  }: { timeoutMs: number; stale: () => boolean; late: (saved: SaveResult, defaults: boolean) => void },
): Promise<Omit<SaveState, 'saving'>> {
  const lateSaved = (defaults: boolean) => (answer: SaveAnswer) => {
    const saved = savedPanel(answer);
    if (saved) late(saved, defaults);
  };
  let answer = await callSave(call, args, timeoutMs, lateSaved(false));
  const retry = !!answer && !('refused' in answer) && !!answer.isError && toolError(answer).code === 'invalid-options';
  const asked = retry ? saveRetryArgs(args) : args;
  if (retry && !stale()) answer = await callSave(call, asked, timeoutMs, lateSaved(true));
  if (!answer) return { error: saveNoAnswer(argsKind(args)) };
  // save.54: the chat gets the arguments of the call that got the JSON-RPC error.
  if ('refused' in answer) return { error: SAVE_FAILED, chat: saveChatText(asked) };
  if (answer.isError) return { error: toolError(answer).message };
  const saved = savedPanel(answer);
  return saved ? { saved, defaults: retry } : { error: saveUnreadable(argsKind(args)) };
}
