import type { App } from '@modelcontextprotocol/ext-apps';

import constants from '@grafana/viz-contract/registry/constants.json';

import type { ChartImage, MessageRequest, RefreshRequest, RenderState } from '../renderer/renderer.js';
import type { McpAppColorMode, McpAppFeedback } from '../src/McpAppShell';
import type { ParsedMetrics } from '../src/metrics/pickViz';
import type { TraceViewResult } from '../src/trace/types';
import { applyHostContext } from './hostContext';
import { loadRenderer, type Renderer } from './loadRenderer';
import { extractToolPayload, parsePrometheusResult } from './parsePrometheusResult';
import { parseTraceResult } from './parseTraceResult';
import { buildVizDebugReport, DEBUG_REPORT_URI } from './vizDebugReport';
import { createVizLog, debugContextLines, type LogEntry, type LogLevel, visible, vizLogLevel } from './vizLog';
import { vizMessageText, vizQueryMessageText } from './vizMessage';
import { vizFailureContext, vizModelContext } from './vizModelContext';
import { isRelativeRange } from './queryMeta';
import { forChart, runVizRefresh, toolError, withType } from './vizRefresh';
import {
  parseSearchHits,
  runVizSave,
  saveChartArgs,
  type SaveSearchHit,
  type SaveSearchKind,
  type SaveState,
  type SaveTarget,
} from './vizSave';
import {
  parseVizArgs,
  parseVizResult,
  shownChart,
  vizCharts,
  type VizArgs,
  type VizNotice,
  type VizResult,
  type VizSpec,
} from './vizSpec';

// Attach handlers before connecting: hosts may deliver results before React's first commit.
/** Source query inputs retained for refresh and range selection. */
export type QueryArgs = {
  expr?: string;
  datasourceUid?: string;
  queryType?: string;
  startTime?: string;
  endTime?: string;
  stepSeconds?: number;
  orgId?: number;
};

export type AppHostSnapshot = {
  result?: ParsedMetrics;
  trace?: TraceViewResult;
  /** The result of query_datasource, which the Renderer draws. */
  viz?: VizResult;
  toolName?: string;
  args?: QueryArgs;
  /** The last arguments of query_datasource, for the viz spec and a refresh (refresh.8). */
  vizArgs?: VizArgs;
  /** The notices of the App for the viz spec of the last refresh only (spec.8, refresh.10). */
  vizNotices?: VizNotice[];
  /** The user's pick (spec.2); undefined when the model or the Source chose the chart (refresh.8). */
  vizChart?: string;
  colorMode: McpAppColorMode;
  /** The IANA time zone of the host context, if it gives one. */
  timeZone?: string;
  status: string;
  isError: boolean;
  /** Transient message about the last user-initiated action. */
  notice?: McpAppFeedback;
  refreshing: boolean;
  /** The host passes tool calls to the server (serverTools), so the viz view can refresh. */
  serverTools: boolean;
  /** The host takes text messages, or does not say (state.20), so the viz view can give Ask in chat. */
  messages: boolean;
  /** The host saves files (downloadFile), so the viz view can give Download chart as PNG. */
  downloads: boolean;
  /** The last Ask in chat: not answered yet, or failed, with the text to copy if any (state.25 to state.27). */
  vizMessage?: { sending: true } | { error: string; text?: string };
  /** The last PNG download of the chart on screen: making the image and saving it, or its error until Close. */
  vizImage?: { saving: true } | { error: string };
  /** The saves of the chart on screen (save.49 to save.56). */
  vizSave?: SaveState;
  /** The save time of the data on screen when a restored relative view has not refreshed yet (`0` for a legacy record with unknown save time) (#1877). */
  vizRestoredAt?: number;
  /**
   * Bumped on each tool input, result and cancellation from the host, never on
   * refresh. Keys the view, so state the user set up for one response does not
   * carry into the next, and marks an in-flight refresh as superseded.
   */
  generation: number;
};

export type AppHostState = {
  getSnapshot: () => AppHostSnapshot;
  subscribe: (listener: () => void) => () => void;
  /** Re-run the same query under the host's authenticated MCP session. */
  refresh: () => Promise<void>;
  /**
   * Answers a RefreshRequest of the Renderer (5-refresh.md). A new result goes to the snapshot, and the view calls
   * update. A failure gives the text for setRefreshed. An older request, or one after a new tool call, gives nothing.
   */
  refreshViz: (request: RefreshRequest) => Promise<{ error: string } | undefined>;
  /**
   * Takes a final state or new notices of the Renderer (onState), for the model context (state.14). generation is the
   * one the Renderer drew for; a state of an older call is dropped.
   */
  reportVizState: (state: RenderState, generation: number) => void;
  /** Takes the message of a Renderer that did not load or whose render threw, for the model context (state.14). */
  reportVizFailure: (message: string, generation: number) => void;
  /** Sends a point of the chart to the conversation (state.21 to state.27). */
  askVizPoint: (spec: VizSpec, request: MessageRequest) => void;
  /** Sends the queries of the chart to the chat with Ask in chat (state.39). */
  askVizQuery: (spec: VizSpec) => void;
  /** Closes the error and the text box of a failed Ask in chat (state.27). */
  closeVizMessage: () => void;
  /**
   * Saves the chart on screen to a dashboard with save_chart (save.48), and once more with no options after
   * invalid-options (save.51). The outcome goes to vizSave. Gives true when the chart is saved. A save while one waits
   * for the Host, a wait that ends with no answer, or a save after a new tool call gives false.
   */
  saveViz: (target: SaveTarget) => Promise<boolean>;
  /** Searches the dashboards or the folders for the form of a save (save.47). Rejects with the text to show. */
  searchVizSave: (kind: SaveSearchKind, query: string) => Promise<SaveSearchHit[]>;
  /** Closes the outcome of the last save, unless it still waits for the Host. */
  closeVizSave: () => void;
  /**
   * Sends a save that the Host refused to the chat, for the model to save (save.53, save.54). It closes the outcome of
   * the save; the message then shows as Ask in chat does (state.26, state.27).
   */
  sendVizSave: () => void;
  /** Shows another chart of the result and tells the model (state.14). */
  pickVizChart: (chart: string) => void;
  /** Hand a brushed window back to the agent as a question. */
  askAboutRange: (fromMs: number, toMs: number) => void;
  /** Ask the host to open a Grafana URL; the iframe cannot navigate itself. */
  openInGrafana: (target: { url: string }) => void;
  /** Load the viz Renderer from its resource on the server, once. */
  loadRenderer: () => Promise<Renderer>;
  /** Takes an entry of onLog of the Renderer (state.43). */
  logViz: (entry: LogEntry) => void;
  /** The logLevel of render: debug with debug true in the last tool arguments, else warn (state.42). */
  vizLogLevel: () => LogLevel;
  /** The entries of the log, oldest first (state.43). */
  vizLogEntries: () => string[];
  /**
   * Gives the debug report of `spec`, the viz spec on screen, to the user (state.47 to state.52): as a file with
   * ui/download-file, or as text for a text box when the Host has no downloadFile or refuses it.
   */
  downloadVizReport: (spec: VizSpec | undefined, dataValues: boolean) => Promise<{ text?: string }>;
  /**
   * Saves the PNG that `capture` makes (the toImage of the Renderer) as a file with ui/download-file, named after
   * `spec`, the viz spec on screen. The outcome goes to vizImage. A download while one runs does nothing. The wait
   * ends with no error after imageTimeoutMs. The outcome is dropped after a new tool call, or when Ask in chat or
   * Save starts.
   */
  downloadVizImage: (spec: VizSpec, capture: () => Promise<ChartImage>) => Promise<void>;
  /** Closes the error of a failed PNG download. */
  closeVizImage: () => void;
  close: () => void;
};

/**
 * The file of a chart image (state.32): the title or the panel type, with no lone surrogate and no hidden characters
 * (state.23 steps 1 and 2), white space and the characters that a file name cannot have as -, cut to
 * maxImageNameChars code points, or chart.
 */
export function vizImageUri(spec: VizSpec): string {
  const shown = visible((spec.panel.title || spec.panel.type).replace(/\p{Cs}/gu, ''));
  const name = [...shown.replace(/\s+|[/\\:*?"<>|]/g, '-')].slice(0, constants.maxImageNameChars.value).join('');
  return `file:///${encodeURIComponent(name || 'chart')}.png`;
}

const WAITING = 'Waiting for query results…';
/** A part of the text of the schema answer of render_grafana_app (schemaAnswerMarker in tools/app.go). */
const SCHEMA_ANSWER = 'Schema of arguments:';
const PREPARING ='Preparing the data source query. The chart draws after the next call.';
const MESSAGE_FAILED = 'The chat did not take the message. Copy the text into the chat.';
const MESSAGE_TOO_LONG = 'This point has too much text to send to the chat.';
const UNAVAILABLE = 'Interactive view unavailable; data remains available in the tool output.';
/** The most dashboards that a search of the form gives. */
const SEARCH_LIMIT = 20;
const SEARCH_UNAVAILABLE = 'Search is not available on this server.';
/** The start of the localStorage key of each saved view (#1845). */
const VIEW_PREFIX = 'grafana-viz-view:';
/**
 * The most saved views in the store. A save removes the views that the user changed or opened least recently. There
 * is no time limit: a limit that removes the other views runs before those views load their records (#1854).
 */
const VIEW_MAX_COUNT = 10;
/** The most characters of one saved view, less than half of the smallest store (about 5 million characters). */
const VIEW_MAX_CHARS = 2 << 20;
/** The age after which a restored relative view refreshes automatically when the host allows server tool calls (#1877). */
const VIEW_REFRESH_AGE_MS = 60_000;

/** The keys of the saved views in the store. Throws with no store. */
const viewKeys = (): string[] =>
  Array.from({ length: localStorage.length }, (_, i) => localStorage.key(i) ?? '').filter((key) =>
    key.startsWith(VIEW_PREFIX),
  );

/** The saved views in the store, the oldest first. A record with no time is the oldest. Throws with no store. */
function savedViews(): Array<{ key: string; savedAt: number }> {
  return viewKeys()
    .map((key) => ({ key, savedAt: Number(/^\{"savedAt":(\d+)/.exec(localStorage.getItem(key) ?? '')?.[1] ?? 0) }))
    .sort((a, b) => a.savedAt - b.savedAt);
}

/** The fields that hold a view. A new call or a failure clears all of them, so no old view stays under the new one. */
const NO_VIEW = {
  result: undefined,
  trace: undefined,
  viz: undefined,
  vizNotices: undefined,
  vizChart: undefined,
  vizMessage: undefined,
  vizSave: undefined,
  vizRestoredAt: undefined,
} as const;

const error = (message: string): McpAppFeedback => ({ tone: 'error', message });

export function createAppHostState(app: App): AppHostState {
  let snapshot: AppHostSnapshot = {
    colorMode: 'light',
    status: WAITING,
    isError: false,
    refreshing: false,
    serverTools: false,
    messages: false,
    downloads: false,
    generation: 0,
  };
  const listeners = new Set<() => void>();

  // The log of the viz view (state.43). debug of the last tool arguments gives its level (state.44).
  const vizDebug = () => snapshot.vizArgs?.debug === true;
  const log = createVizLog(vizDebug);
  // Each call to the Host, and its answer if it is an error (state.44). The method and the tool name only: the
  // arguments and the answer can have values of the data (tool.62).
  const logged = <T>(method: string, call: Promise<T>): Promise<T> => {
    log.app('debug', 'host call', { method });
    return call.then(
      (result) => {
        if ((result as { isError?: boolean } | undefined)?.isError) log.app('warn', 'host answer is an error', { method });
        return result;
      },
      (cause: unknown) => {
        log.app('warn', 'host call failed', { method, error: cause instanceof Error ? cause.name : 'unknown' });
        throw cause;
      },
    );
  };
  const callServerTool = (params: Parameters<App['callServerTool']>[0]) =>
    logged(`tools/call ${params.name}`, app.callServerTool(params));
  const sendMessage = (params: Parameters<App['sendMessage']>[0]) => logged('ui/message', app.sendMessage(params));
  const updateModelContext = (params: Parameters<App['updateModelContext']>[0]) =>
    logged('ui/update-model-context', app.updateModelContext(params));

  const set = (patch: Partial<AppHostSnapshot>) => {
    snapshot = { ...snapshot, ...patch };
    for (const listener of listeners) listener();
  };

  /**
   * Parse a tool result onto the snapshot. Shared by the first render and refresh.
   * `patch` rides along in the same update, so listeners see one change. `saved` is the saved view of a
   * query_datasource result (#1845): it replaces the result and the arguments in that update.
   */
  const applyResult = (
    response: unknown,
    patch: Partial<AppHostSnapshot> = {},
    saved?: Pick<AppHostSnapshot, 'vizArgs' | 'viz' | 'vizChart' | 'vizRestoredAt'>,
  ): boolean => {
    const { payload, channel } = extractToolPayload(response);

    if (channel === 'oversized') {
      set({
        ...patch,
        isError: true,
        status: 'This result is too large for the interactive view. The data is in the tool output.',
      });
      return false;
    }

    if (channel === 'none') {
      set({
        ...patch,
        isError: true,
        status:
          'The host delivered a result with no readable payload (neither structuredContent nor a JSON text block).',
      });
      return false;
    }

    if (snapshot.toolName === 'query_datasource') {
      const viz = parseVizResult(payload);
      if (viz && snapshot.vizArgs) {
        set({ ...patch, ...NO_VIEW, viz, isError: false, ...saved });
        return true;
      }
      set({ ...patch, isError: true, status: UNAVAILABLE });
      return false;
    }

    const trace = snapshot.toolName === 'get_tempo_trace' ? parseTraceResult(payload) : undefined;
    if (trace) {
      set({ ...patch, ...NO_VIEW, trace, isError: false });
      return true;
    }

    const parsed = snapshot.toolName === 'get_tempo_trace' ? undefined : parsePrometheusResult(payload);
    if (!parsed) {
      set({
        ...patch,
        isError: true,
        status: UNAVAILABLE,
      });
      return false;
    }

    set({ ...patch, ...NO_VIEW, result: parsed, isError: false });
    return true;
  };

  // The model context of the viz view (state.14 to state.17): the last state of the Renderer, and whether a context
  // went to the model. Once one did, each new state replaces it, so the model never keeps an old one.
  let vizState: RenderState | undefined;
  let contextSent = false;
  // The view came from a saved record (#1845), so it is not what the model asked for (state.16).
  let restored = false;
  // The id of the last message to the chat. Only its answer counts (state.26, state.27).
  let lastMessage = 0;
  // The newest save started, and the save whose panel vizSave shows.
  let lastSave = 0;
  let shownSave = 0;
  // The id of the last PNG download. Only its outcome counts.
  let lastImage = 0;

  const sendModelContext = (build: () => string) => {
    if (!app.getHostCapabilities()?.updateModelContext) return;
    let text: string;
    try {
      text = build();
    } catch {
      // A result with no valid data range; the context must not fail the draw or a refresh.
      return;
    }
    contextSent = true;
    // With debug true, the entries of the log follow the text (state.45).
    if (vizDebug()) text = [text, ...debugContextLines(log.entries())].join('\n');
    // The context only helps a later turn; a host that refuses it leaves the view as it is.
    void updateModelContext({ content: [{ type: 'text', text }] }).catch(() => {});
  };

  const sendVizContext = () => {
    const { vizArgs, viz, vizChart, vizRestoredAt } = snapshot;
    const state = vizState;
    if (vizArgs && viz && state) sendModelContext(() => vizModelContext(vizArgs, viz, state, vizChart, vizRestoredAt));
  };

  // The localStorage key of this view: the viewUUID of the result, which the host replays when it remounts the App
  // (#1845). A host that strips _meta gives none, and then the view is not saved.
  let viewKey: string | undefined;
  // When the data currently on screen was captured/saved, preserved across remounts and chart picks (#1877).
  let dataSavedAt: number | undefined;

  const saveView = () => {
    const { vizArgs, vizChart, viz } = snapshot;
    if (!viewKey || !vizArgs || !viz) return;
    const now = Date.now();
    // savedAt comes first, so savedViews reads it with no parse of the result.
    // Only write dataSavedAt when known so a legacy record never stamps its remount time as the data capture time.
    const record = JSON.stringify(
      dataSavedAt !== undefined
        ? { savedAt: now, dataSavedAt, vizArgs, vizChart, viz }
        : { savedAt: now, vizArgs, vizChart, viz },
    );
    // A view over the limit keeps its older record, and removes no other view.
    if (record.length > VIEW_MAX_CHARS) return;
    try {
      for (;;) {
        try {
          localStorage.setItem(viewKey, record);
          // The store keeps the views of the last saves only, so the results of old views do not stay in it. The
          // records are read only when there are too many.
          if (viewKeys().length > VIEW_MAX_COUNT) {
            const others = savedViews().filter(({ key }) => key !== viewKey);
            for (const { key } of others.slice(0, others.length + 1 - VIEW_MAX_COUNT)) localStorage.removeItem(key);
          }
          return;
        } catch (cause) {
          // Only a full store frees space: the oldest other view goes, and the save runs again. With no other view
          // to remove, the older record of this view stays.
          const full = (cause as { name?: string } | null)?.name === 'QuotaExceededError';
          const oldest = full ? savedViews().find(({ key }) => key !== viewKey) : undefined;
          if (!oldest) return;
          localStorage.removeItem(oldest.key);
        }
      }
    } catch {
      // The host gives no store.
    }
  };

  /** The saved range, chart and result of a view, to draw in place of the result that the host replayed. */
  const loadView = (
    key: string,
  ): (Pick<AppHostSnapshot, 'vizArgs' | 'viz' | 'vizChart'> & { dataSavedAt?: number }) | undefined => {
    let saved: { savedAt?: unknown; dataSavedAt?: unknown; vizArgs?: unknown; vizChart?: unknown; viz?: unknown } | null;
    try {
      saved = JSON.parse(localStorage.getItem(key) ?? 'null');
    } catch {
      return undefined;
    }
    const vizArgs = parseVizArgs(saved?.vizArgs);
    const viz = parseVizResult(saved?.viz);
    if (!vizArgs || !viz) return undefined;
    // Legacy records lack dataSavedAt and rewrote savedAt on every remount, so do not fall back to savedAt.
    const rawSavedAt = saved?.dataSavedAt;
    const savedTime =
      typeof rawSavedAt === 'number' && Number.isFinite(rawSavedAt) && rawSavedAt > 0 && rawSavedAt <= 8.64e15
        ? rawSavedAt
        : undefined;
    return {
      vizArgs,
      viz,
      vizChart: typeof saved?.vizChart === 'string' ? saved.vizChart : undefined,
      dataSavedAt: savedTime,
    };
  };

  // The old Renderer stays mounted until React commits the new call, so it can still report.
  const isStale = (generation: number) => generation !== snapshot.generation;

  const reportVizFailure = (message: string, generation: number) => {
    if (isStale(generation)) return;
    const { vizArgs, viz, vizChart } = snapshot;
    vizState = undefined;
    if (vizArgs && viz) sendModelContext(() => vizFailureContext(vizArgs, viz, message, vizChart));
  };

  /** Saves one file with ui/download-file. Gives false when the Host has no downloadFile, refuses it or fails. */
  const downloadFile = async (resource: { uri: string; mimeType: string } & ({ text: string } | { blob: string })) => {
    if (!app.getHostCapabilities()?.downloadFile) return false;
    try {
      const result = await logged('ui/download-file', app.downloadFile({ contents: [{ type: 'resource', resource }] }));
      return !result.isError;
    } catch {
      return false;
    }
  };

  const downloadVizReport = async (spec: VizSpec | undefined, dataValues: boolean) => {
    const report = buildVizDebugReport({
      hostInfo: app.getHostVersion(),
      hostCapabilities: app.getHostCapabilities(),
      args: snapshot.vizArgs,
      state: vizState,
      spec,
      dataValues,
      entries: log.entries(),
    });
    const text = JSON.stringify(report, null, 2);
    // The report goes only to the user, never to the model (state.52).
    return (await downloadFile({ uri: DEBUG_REPORT_URI, mimeType: 'application/json', text })) ? {} : { text };
  };

  // As the debug report, the image goes only to the user, never to the model.
  const downloadVizImage = async (spec: VizSpec, capture: () => Promise<ChartImage>) => {
    const { vizImage, downloads, generation } = snapshot;
    if (!downloads || (vizImage && 'saving' in vizImage)) return;
    // The banner shows the latest action, so an older Ask in chat error goes.
    closeVizMessage();
    const id = ++lastImage;
    const finish = (error?: string) => {
      clearTimeout(timeout);
      if (id !== lastImage || isStale(generation)) return;
      lastImage++;
      set({ vizImage: error ? { error } : undefined });
    };
    // state.33: a Host that never answers can still have saved the file, so the wait ends with no error.
    const timeout = setTimeout(() => finish(), constants.imageTimeoutMs.value);
    set({ vizImage: { saving: true } });
    try {
      const { data } = await capture();
      finish((await downloadFile({ uri: vizImageUri(spec), mimeType: 'image/png', blob: data })) ? undefined : 'The chart image was not saved.');
    } catch {
      finish('Could not make an image of the chart.');
    }
  };

  const closeVizImage = () => {
    if (snapshot.vizImage && 'error' in snapshot.vizImage) set({ vizImage: undefined });
  };

  // The banner shows the latest action, so a newer Ask in chat or Save drops a download wait as well
  // as its error, and that download's outcome no longer shows.
  const leaveVizImage = () => {
    if (!snapshot.vizImage) return;
    lastImage++;
    set({ vizImage: undefined });
  };

  const pickVizChart = (chart: string) => {
    const { viz, vizChart } = snapshot;
    if (!viz || !vizCharts(viz).includes(chart) || chart === shownChart(viz, vizChart)) return;
    // App notices belong to one refresh (spec.8).
    set({ vizChart: chart, vizNotices: undefined });
    saveView();
    // Uses the last state; the Renderer reports again only on a change (state.12).
    sendVizContext();
  };

  const reportVizState = (state: RenderState, generation: number) => {
    if (isStale(generation)) return;
    vizState = state;
    log.app(state.state === 'error' ? 'error' : 'info', 'final state', {
      state: state.state,
      notices: state.notices.length,
    });
    // Skip a first ready draw with no notices (state.16), unless the user picked another chart while it loaded, the
    // view is a restored one (the old App cleared its model context when the host closed it), or the arguments have
    // debug true (state.45).
    const { viz, vizChart } = snapshot;
    const picked = !!viz && shownChart(viz, vizChart) !== viz.chart;
    if (state.state !== 'ready' || state.notices.length > 0 || contextSent || picked || restored || vizDebug()) {
      sendVizContext();
    }
  };

  /** A new tool call from the host supersedes any refresh still in flight, and starts a new model context. */
  const nextCall = (): Partial<AppHostSnapshot> => {
    // The host keeps the last context until the next one; the context of the last call describes a chart that is gone.
    if (contextSent) void updateModelContext({ content: [] }).catch(() => {});
    vizState = undefined;
    contextSent = false;
    restored = false;
    viewKey = undefined;
    dataSavedAt = undefined;
    // The answer to a message about the last chart changes nothing.
    lastMessage++;
    return { generation: snapshot.generation + 1, notice: undefined, refreshing: false, vizImage: undefined };
  };

  app.ontoolinput = (params) => {
    const call = params.arguments;
    const incoming = call?.arguments;
    if (!incoming || typeof incoming !== 'object' || Array.isArray(incoming)) return;
    // The previous chart is not this query's; keeping it would title old data
    // with the new expression until the result arrives.
    const toolName = typeof call.toolName === 'string' ? call.toolName : undefined;
    set({
      ...nextCall(),
      ...NO_VIEW,
      toolName,
      args: { ...incoming, ...(typeof call.orgId === 'number' ? { orgId: call.orgId } : {}) } as QueryArgs,
      vizArgs: toolName === 'query_datasource' ? parseVizArgs(incoming) : undefined,
      isError: false,
      status: WAITING,
    });
    // The capabilities of the Host, by name only (state.44).
    const capabilities = Object.keys(app.getHostCapabilities() ?? {}).sort().join(',');
    log.app('debug', 'host capabilities', { capabilities });
  };

  app.ontoolresult = (response) => {
    // A query_datasource call with no arguments asks the server for the schema of the tool. The answer is a tool
    // error for the model, and no query ran, so the view does not say that a query failed (#1826). The text of the
    // answer tells it from other errors of such a call: the App does not get the arguments when the model leaves
    // them out, and a call with no arguments can fail in other ways.
    const schemaAnswer = response.content?.some((item) => item.type === 'text' && item.text.includes(SCHEMA_ANSWER));
    if (response.isError && schemaAnswer) {
      set({ ...nextCall(), ...NO_VIEW, isError: false, status: PREPARING });
      return;
    }
    if (response.isError) {
      set({
        ...nextCall(),
        ...NO_VIEW,
        isError: true,
        status: 'The query failed. Check the query inputs and datasource access, then run render_grafana_app again.',
      });
      return;
    }
    // An unreadable result replaces the previous chart rather than sitting under it.
    const patch = { ...nextCall(), ...NO_VIEW };
    const viewUUID = response._meta?.viewUUID;
    const key = typeof viewUUID === 'string' ? VIEW_PREFIX + viewUUID : undefined;
    const loaded = key ? loadView(key) : undefined;
    let savedPatch: Pick<AppHostSnapshot, 'vizArgs' | 'viz' | 'vizChart' | 'vizRestoredAt'> | undefined;
    if (loaded) {
      const { dataSavedAt: savedTime, ...savedView } = loaded;
      // 0 marks a legacy record whose data capture time is unknown (older builds rewrote savedAt on remount).
      const vizRestoredAt = isRelativeRange(savedView.vizArgs!) ? (savedTime ?? 0) : undefined;
      savedPatch = { ...savedView, vizRestoredAt };
    }
    // The saved view goes in the same update as the result, so no listener gets the replayed result first.
    if (applyResult(response, patch, savedPatch) && snapshot.viz) {
      viewKey = key;
      restored = !!loaded;
      dataSavedAt = loaded ? loaded.dataSavedAt : Date.now();
      // A restored view is in use, so it is saved again as the newest view while keeping dataSavedAt.
      if (loaded) saveView();
      const restoredAt = snapshot.vizRestoredAt;
      if (restoredAt !== undefined && (restoredAt === 0 || Date.now() - restoredAt >= VIEW_REFRESH_AGE_MS)) {
        const restoredGen = snapshot.generation;
        void connected.then(
          () => {
            if (!isStale(restoredGen) && snapshot.serverTools && snapshot.vizRestoredAt !== undefined) {
              void refreshViz({ id: `restore-${restoredGen}`, cause: 'refresh' });
            }
          },
          () => {},
        );
      }
    }
  };

  app.ontoolcancelled = () => {
    set({ ...nextCall(), ...NO_VIEW, isError: true, status: 'The query was cancelled.' });
  };

  app.onhostcontextchanged = (context) => {
    const colorMode = applyHostContext(context);
    const timeZone = typeof context.timeZone === 'string' && context.timeZone ? context.timeZone : undefined;
    if (colorMode || timeZone) set({ ...(colorMode ? { colorMode } : {}), ...(timeZone ? { timeZone } : {}) });
  };

  app.onteardown = async () => {
    set({ ...nextCall(), ...NO_VIEW, isError: true, status: 'Grafana App closed.' });
    return {};
  };

  // The host capabilities arrive in the handshake; the Renderer load reads them.
  const connected = app.connect();
  connected
    .then(() => {
      const capabilities = app.getHostCapabilities();
      // A Host with no message capability can still take ui/message (state.20).
      const messages = !capabilities?.message || !!capabilities.message.text;
      set({ serverTools: !!capabilities?.serverTools, messages, downloads: !!capabilities?.downloadFile });
      // The host context arrives during the handshake; replay it once connected.
      const context = app.getHostContext();
      if (context) app.onhostcontextchanged?.(context);
    })
    .catch(() => {
      set({
        ...NO_VIEW,
        isError: true,
        status: 'Could not connect to the MCP host. Reopen the Grafana App to try again.',
      });
    });

  const refresh = async () => {
    const args = snapshot.args;
    if (!args?.expr || !args.datasourceUid || snapshot.toolName !== 'query_prometheus') return;
    const generation = snapshot.generation;
    // Once the host has delivered a newer call, this refresh's outcome is stale.
    const superseded = () => snapshot.generation !== generation;
    set({ refreshing: true, notice: undefined });
    try {
      const response = await callServerTool({ name: snapshot.toolName, arguments: { ...args } });
      if (superseded()) return;
      if (response.isError) {
        set({ notice: error('The refresh query failed. The chart still shows the previous result.') });
      } else if (!applyResult(response)) {
        set({ notice: error('Refresh returned a result the app could not read.') });
      }
    } catch (cause) {
      if (superseded()) return;
      // A host may decline the call, or require an approval the user dismissed.
      set({ notice: error(`Could not refresh: ${cause instanceof Error ? cause.message : String(cause)}`) });
    } finally {
      if (!superseded()) set({ refreshing: false });
    }
  };

  // The org of the chart, for each call that the App makes (orgId of render_grafana_app).
  const withOrg = <T extends Record<string, unknown>>(args: T) => {
    const orgId = snapshot.args?.orgId;
    return orgId === undefined ? args : { ...args, orgId };
  };

  // The id of the last RefreshRequest. Only its result is drawn (refresh.14).
  let lastRefresh: string | undefined;

  const refreshViz = async (request: RefreshRequest) => {
    const { vizArgs, viz, vizChart, generation } = snapshot;
    if (!vizArgs || !viz) return { error: 'There is no query to refresh.' };
    // Ask for the picked chart, so it doesn't change under the user (refresh.9). Another chart than the one of
    // type gets no options, and the new result then has none, so the kept arguments lose them too.
    const asked = vizChart ? forChart(vizArgs, vizChart) : vizArgs;
    lastRefresh = request.id;
    const stale = () => lastRefresh !== request.id || snapshot.generation !== generation;
    const call = (args: VizArgs) =>
      callServerTool({
        name: 'render_grafana_app',
        arguments: withOrg({ toolName: 'query_datasource', arguments: args }),
      });
    try {
      const outcome = await runVizRefresh(call, asked, shownChart(viz, vizChart), request, stale);
      if (stale()) return undefined;
      if ('error' in outcome) return outcome;
      // After type-mismatch the Source chose the chart (refresh.10); otherwise keep the model's type (refresh.8).
      const keptPick = vizChart !== undefined && !outcome.mismatch;
      // Keep a pick made during the refresh if the result has it, else this refresh's pick if the Source kept it.
      const later = snapshot.vizChart;
      const keptLater = later !== undefined && later !== vizChart && vizCharts(outcome.viz).includes(later);
      const before = shownChart(snapshot.viz ?? viz, later);
      const wasRestored = snapshot.vizRestoredAt !== undefined;
      dataSavedAt = Date.now();
      let nextChart: string | undefined;
      if (keptLater) {
        nextChart = later;
      } else if (keptPick) {
        nextChart = vizChart;
      }
      set({
        vizArgs: keptPick ? withType(outcome.args, vizArgs.type) : outcome.args,
        viz: outcome.viz,
        vizNotices: outcome.notices,
        vizChart: nextChart,
        vizRestoredAt: undefined,
      });
      saveView();
      // Tell the model of a new range (state.14), of a refreshed restored view (#1877), or of a new chart once it has a context.
      const changed = contextSent && (wasRestored || shownChart(outcome.viz, snapshot.vizChart) !== before);
      if (request.cause === 'timeRange' || changed) sendVizContext();
      return undefined;
    } catch (cause) {
      // A host may decline the call, or require an approval the user dismissed.
      return stale() ? undefined : { error: cause instanceof Error ? cause.message : String(cause) };
    }
  };

  const messageSending = () => !!snapshot.vizMessage && 'sending' in snapshot.vizMessage;

  /** Sends a text to the conversation, one at a time, and shows its answer (state.26, state.27). */
  const sendVizMessage = (text: string) => {
    const id = ++lastMessage;
    const answer = (failed: boolean) => {
      clearTimeout(timeout);
      // A late answer, or one about an older chart, changes nothing.
      if (id !== lastMessage) return;
      lastMessage++;
      set({ vizMessage: failed ? { error: MESSAGE_FAILED, text } : undefined });
    };
    // With no answer, the Host can still have the message, so the App shows no error (state.27).
    const timeout = setTimeout(() => answer(false), constants.messageTimeoutMs.value);
    leaveVizImage();
    set({ vizMessage: { sending: true } });
    sendMessage({ role: 'user', content: [{ type: 'text', text }] }).then(
      (result) => answer(!!result.isError),
      () => answer(true),
    );
  };

  const askVizPoint = (spec: VizSpec, request: MessageRequest) => {
    if (messageSending()) return;
    const text = vizMessageText(spec, request);
    if (text === undefined) {
      leaveVizImage();
      set({ vizMessage: { error: MESSAGE_TOO_LONG } });
    } else sendVizMessage(text);
  };

  // state.39 to state.41: the App shows the control only when the text fits (state.40).
  const askVizQuery = (spec: VizSpec) => {
    if (messageSending()) return;
    const text = vizQueryMessageText(spec);
    if (text !== undefined) sendVizMessage(text);
  };

  const sendVizSave = () => {
    const text = snapshot.vizSave?.chat;
    if (!text || snapshot.vizSave?.saving || messageSending()) return;
    set({ vizSave: undefined });
    sendVizMessage(text);
  };

  const closeVizMessage = () => {
    if (snapshot.vizMessage && 'error' in snapshot.vizMessage) set({ vizMessage: undefined });
  };

  const saveViz = async (target: SaveTarget) => {
    const { vizArgs, viz, vizChart, vizSave, generation } = snapshot;
    if (!vizArgs || !viz || vizSave?.saving) return false;
    // An answer after a new tool call is about a chart that is gone.
    const stale = () => snapshot.generation !== generation;
    const id = ++lastSave;
    leaveVizImage();
    // A new save keeps the saved panel on screen until it has one of its own.
    set({ vizSave: { saving: true, saved: vizSave?.saved, defaults: vizSave?.defaults } });
    const outcome = await runVizSave(
      (args) => callServerTool({ name: 'save_chart', arguments: withOrg(args) }),
      saveChartArgs(vizArgs, viz, shownChart(viz, vizChart), target),
      {
        timeoutMs: constants.saveTimeoutMs.value,
        stale,
        // save.56: a late result is a saved panel, also while a newer save waits.
        // A late panel does not replace the panel of a newer save.
        late: (saved, defaults) => {
          if (stale() || id < shownSave) return;
          shownSave = id;
          set({ vizSave: { saving: !!snapshot.vizSave?.saving, saved, defaults } });
          closeVizMessage();
          closeVizImage();
        },
      },
    );
    if (stale()) return false;
    // A failed save keeps the saved panel on screen.
    if (outcome.saved) shownSave = id;
    const { saved, defaults } = outcome.saved ? outcome : (snapshot.vizSave ?? {});
    set({ vizSave: { saving: false, ...outcome, saved, defaults } });
    // An older Ask in chat or PNG error would hide the saved panel.
    if (outcome.saved) {
      closeVizMessage();
      closeVizImage();
    }
    return !!outcome.saved;
  };

  const searchVizSave = async (kind: SaveSearchKind, query: string) => {
    let call: Parameters<App['callServerTool']>[0];
    if (kind === 'dashboard') {
      call = { name: 'search_dashboards', arguments: withOrg({ ...(query ? { query } : {}), limit: SEARCH_LIMIT }) };
    } else if (kind === 'folder') {
      call = { name: 'search_folders', arguments: withOrg({ query }) };
    } else if (query) {
      // search_notebooks needs a query; with none, the newest notebooks.
      call = { name: 'search_notebooks', arguments: withOrg({ query, limit: SEARCH_LIMIT }) };
    } else {
      call = { name: 'list_notebooks', arguments: withOrg({ limit: SEARCH_LIMIT }) };
    }
    const result = await callServerTool(call).catch(() => {
      // A JSON-RPC error: the server has no search tools, or the Host refused the call.
      throw new Error(SEARCH_UNAVAILABLE);
    });
    if (result.isError) throw new Error(toolError(result).message || 'The search failed.');
    const hits = parseSearchHits(extractToolPayload(result).payload, kind);
    if (!hits) throw new Error('The App cannot read the search result.');
    return hits;
  };

  const closeVizSave = () => {
    if (snapshot.vizSave && !snapshot.vizSave.saving) set({ vizSave: undefined });
  };

  const askAboutRange = (fromMs: number, toMs: number) => {
    const expr = snapshot.args?.expr ?? 'this query';
    const from = new Date(fromMs).toISOString();
    const to = new Date(toMs).toISOString();
    void sendMessage({
      role: 'user',
      content: [
        {
          type: 'text',
          text:
            `Look at \`${expr}\` between ${from} and ${to} and explain what happened in that window. ` +
            `Check related metrics if the cause is not visible in this one.`,
        },
      ],
    }).catch(() => set({ notice: error('Could not send the selection to the agent.') }));
  };

  const openInGrafana = ({ url }: { url: string }) => {
    if (!url) return;
    void logged('ui/open-link', app.openLink({ url }))
      .then((response) => {
        set({ notice: response.isError ? error('The host could not open Grafana. Try the link again.') : undefined });
      })
      .catch(() => set({ notice: error('Could not open Grafana. Try the link again.') }));
  };

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    refresh,
    refreshViz,
    reportVizState,
    reportVizFailure,
    askVizPoint,
    askVizQuery,
    closeVizMessage,
    saveViz,
    searchVizSave,
    closeVizSave,
    sendVizSave,
    pickVizChart,
    askAboutRange,
    openInGrafana,
    // A host may deliver the result before the handshake ends; a failed handshake already shows its own error.
    loadRenderer: () =>
      connected.then(() => loadRenderer(app, (params) => logged('resources/read', app.readServerResource(params)))),
    logViz: (entry) => log.renderer(entry),
    vizLogLevel: () => vizLogLevel(vizDebug()),
    vizLogEntries: () => log.entries(),
    downloadVizReport,
    downloadVizImage,
    closeVizImage,
    close: () => void app.close(),
  };
}
