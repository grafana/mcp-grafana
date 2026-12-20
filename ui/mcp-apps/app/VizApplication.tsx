import { css } from '@emotion/css';
import { type MutableRefObject, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { createPortal, flushSync } from 'react-dom';

import type { MessageRequest, RefreshRequest, RenderHandle, RenderState } from '../renderer/renderer.js';
import { isSafeGrafanaUrl } from '../src/grafanaLink';
import { type McpAppFeedback, McpAppShell } from '../src/McpAppShell';
import { QueryBlock, type QueryBlockQuery } from '../src/QueryBlock';
import '../styles.css';
import type { AppHostState } from './appHostState';
import { ChartPicker } from './ChartPicker';
import { DebugReport, DebugReportPlaceholder } from './DebugReport';
import { SaveChart } from './SaveChart';
import { VizMessageError } from './VizMessageError';
import { vizQueryMessageText } from './vizMessage';
import { queryMeta } from './queryMeta';
import { type SaveResult, saveKinds, savedTarget } from './vizSave';
import type { Renderer } from './loadRenderer';
import { buildVizSpec, shownChart, type VizArgs, type VizSpec, vizCharts, vizDatasourceLabel } from './vizSpec';
import type { LogEntry, LogLevel } from './vizLog';

/** The controls of the App in the Renderer toolbar: one row that gives up width first (renderer.81, renderer.89). */
const toolbarClass = css({ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 });
// The Renderer root has the panel background of its theme, which the visual refresh theme makes darker than the card.
// The card shows through, so the toolbar sits on the card above the chart, as it does in Grafana.
const rendererClass = css({ '& > div': { background: 'transparent' } });
/** The options that a save dropped, on their own line below the dashboard. */
const droppedClass = css({ display: 'block' });

// The query text of the common data sources: Prometheus and Loki, SQL, Graphite, and others.
const QUERY_TEXT_FIELDS = ['expr', 'rawSql', 'query', 'queryText', 'target'];

/**
 * The text of each query: its first query field with text, or the query as JSON when it has none. The arguments are
 * the model's, unchecked until the server runs them, so an entry that is not an object is left out.
 */
export function queryTexts(args: VizArgs): QueryBlockQuery[] {
  return args.queries
    .filter((entry: unknown) => typeof entry === 'object' && entry !== null && !Array.isArray(entry))
    .map(({ refId, ...query }) => {
      const text = QUERY_TEXT_FIELDS.map((name) => query[name]).find(
        (value): value is string => typeof value === 'string' && value.trim() !== '',
      );
      return { refId: typeof refId === 'string' ? refId : '', text: text?.trim() ?? JSON.stringify(query) };
    });
}

/**
 * The outcome of a save (save.50): the dashboard and the options that it dropped. After invalid-options, it also says
 * that the panel has the default options (save.51). The link to the dashboard is the action of the banner.
 */
function SavedMessage({ saved, defaults }: { saved: SaveResult; defaults?: boolean }) {
  return (
    <>
      Saved to {savedTarget(saved).target.title}.
      {defaults && (
        <span className={droppedClass}>
          The options of this chart are not valid now. The panel has the default options.
        </span>
      )}
      {saved.dropped.length > 0 && <span className={droppedClass}>Options not saved: {saved.dropped.join(', ')}.</span>}
    </>
  );
}

/** Draws the result of query_datasource with the viz contract Renderer. */
export function VizApplication({ host }: { host: AppHostState }) {
  const state = useSyncExternalStore(host.subscribe, host.getSnapshot, host.getSnapshot);
  const { viz, vizArgs, vizNotices, vizChart, vizMessage, vizSave, colorMode, timeZone } = state;
  const spec = useMemo(
    () =>
      viz && vizArgs ? buildVizSpec(vizArgs, viz, { theme: colorMode, timeZone }, vizChart, vizNotices) : undefined,
    [viz, vizArgs, vizNotices, vizChart, colorMode, timeZone],
  );
  const chart = viz ? shownChart(viz, vizChart) : undefined;
  const charts = viz ? vizCharts(viz) : [];
  const queries = useMemo(() => (vizArgs ? queryTexts(vizArgs) : []), [vizArgs]);
  const meta = useMemo(
    () => (vizArgs && viz ? queryMeta(vizArgs, viz, timeZone) : undefined),
    [vizArgs, viz, timeZone],
  );
  // The last state of the Renderer. GrafanaApplication remounts this view for each call, which clears it.
  const [renderState, setRenderState] = useState<RenderState['state']>();
  // The handle of the Renderer, for the image of the chart. RendererView sets it.
  const renderHandle = useRef<RenderHandle | null>(null);
  let imageFeedback: McpAppFeedback | undefined;
  if (state.vizImage) {
    imageFeedback =
      'saving' in state.vizImage
        ? { tone: 'info', message: 'Making the image of the chart…' }
        : { tone: 'error', message: state.vizImage.error, onDismiss: { onClick: host.closeVizImage } };
  }
  // state.38 to state.40: Ask in chat for the queries, while the chart is ready or has no data, when the Host takes
  // text and the text fits.
  const askQuery = useMemo(
    () =>
      spec &&
      state.messages &&
      (renderState === 'ready' || renderState === 'no-data') &&
      vizQueryMessageText(spec) !== undefined
        ? () => host.askVizQuery(spec)
        : undefined,
    [host, spec, state.messages, renderState],
  );
  let messageFeedback: McpAppFeedback | undefined;
  if (vizMessage) {
    messageFeedback =
      'sending' in vizMessage
        ? { tone: 'info', message: 'Sending to the chat…' }
        : {
            tone: 'error',
            message: <VizMessageError {...vizMessage} />,
            onDismiss: { onClick: host.closeVizMessage },
          };
  }
  // A failed load of the Renderer. GrafanaApplication remounts this view for each new result, which clears it.
  const [loadFailure, setLoadFailure] = useState<string>();
  // The ends of the Renderer toolbar (renderer.81, renderer.113): the picker at the start; Save, then debug at the very
  // end, after the time controls. They go with each render, also with no control: a refresh can bring one, and an
  // empty slot takes no height (renderer.82).
  const [toolbarStart] = useState(() => Object.assign(document.createElement('div'), { className: toolbarClass }));
  const [toolbarEnd] = useState(() => Object.assign(document.createElement('div'), { className: toolbarClass }));
  // Grafana's time picker consumes outside interactions. Close it before a pointer
  // interaction with our toolbar controls, allowing the original click to continue.
  useEffect(() => {
    const handoff = (event: PointerEvent) => {
      if (!(event.target instanceof Node) || (!toolbarStart.contains(event.target) && !toolbarEnd.contains(event.target))) return;
      const root = toolbarStart.closest('[data-testid="viz-renderer"]');
      const time = root?.querySelector<HTMLButtonElement>(
        'button[data-testid="data-testid TimePicker Open Button"][aria-expanded="true"]'
      );
      if (time) {
        flushSync(() => time.click());
      }
    };
    window.addEventListener('pointerdown', handoff, true);
    return () => window.removeEventListener('pointerdown', handoff, true);
  }, [toolbarStart, toolbarEnd]);
  // The form of a save. A new call remounts this view, which closes it.
  const [saveOpen, setSaveOpen] = useState(false);
  // save.53: only a Host that takes text messages gets the control that sends a refused save to the chat (state.20).
  // It waits for a message that is sending (state.26).
  const messageSending = !!vizMessage && 'sending' in vizMessage;
  const sendSaveToChat = vizSave?.chat && state.messages && !messageSending ? host.sendVizSave : undefined;
  // While the form is open, it shows the wait and a failed save itself (save.49, save.52). A saved panel shows also
  // while a newer save waits (save.56); Close then waits too. With the form closed, a failed save shows over it.
  const saved = vizSave?.saved && savedTarget(vizSave.saved);
  const savedUrl = saved?.target.url;
  let saveFeedback: McpAppFeedback | undefined;
  if (vizSave) {
    if (!saveOpen && !vizSave.saving && vizSave.error) {
      saveFeedback = {
        tone: 'error',
        message: vizSave.error,
        // Close, also for a refused save: Send to chat is in the form (save.53).
        onDismiss: { onClick: host.closeVizSave },
      };
    } else if (vizSave.saved) {
      saveFeedback = {
        tone: 'success',
        message: <SavedMessage saved={vizSave.saved} defaults={vizSave.defaults} />,
        ...(isSafeGrafanaUrl(savedUrl) && {
          // The iframe cannot navigate itself; the Host opens the link (spec.7).
          action: { label: `Open ${saved!.kind}`, onClick: () => host.openInGrafana({ url: savedUrl }) },
        }),
        onDismiss: { onClick: host.closeVizSave, disabled: vizSave.saving },
      };
    } else if (!saveOpen && vizSave.saving) {
      saveFeedback = { tone: 'info', message: 'Saving the chart…' };
    }
  }
  const controls = !!viz && !state.isError && !loadFailure;
  let feedback: McpAppFeedback | undefined = imageFeedback ?? messageFeedback ?? saveFeedback;
  if (state.isError) {
    feedback = { tone: 'error', message: state.status };
  } else if (loadFailure) {
    feedback = { tone: 'error', message: loadFailure };
  } else if (vizArgs && !viz) {
    feedback = { tone: 'info', message: state.status };
  }

  return (
    <McpAppShell
      product="Grafana"
      layout="wide"
      colorMode={colorMode}
      // Until the arguments arrive, the card shows the status; then the query block leads the view. Errors go to the
      // feedback banner; repeating them here reads as a stutter.
      summary={
        vizArgs
          ? undefined
          : { label: 'Data source query', title: 'Query result', description: state.isError ? undefined : state.status }
      }
      feedback={feedback}
    >
      {vizArgs && (
        <QueryBlock
          datasource={vizDatasourceLabel(vizArgs, viz)}
          datasourceTitle={vizArgs.datasourceUid}
          queries={queries}
          meta={meta}
          onAsk={askQuery}
          askBusy={messageSending}
        />
      )}
      {spec && !loadFailure ? (
        <RendererView
          spec={spec}
          load={host.loadRenderer}
          host={host}
          onLoadError={setLoadFailure}
          // Read when the Renderer draws: the load waits for the handshake, so serverTools is known by then. With no
          // server tool calls a refresh cannot run, so the Renderer shows no Refresh or time picker (refresh.1).
          refresh={() => (host.getSnapshot().serverTools ? host.refreshViz : undefined)}
          message={() => (host.getSnapshot().messages ? host.askVizPoint : undefined)}
          toolbarStart={toolbarStart}
          toolbarEnd={toolbarEnd}
          // GrafanaApplication remounts this view for each call, so the generation is the one of this spec.
          onState={(next) => {
            setRenderState(next.state);
            host.reportVizState(next, state.generation);
          }}
          onLog={host.logViz}
          logLevel={host.vizLogLevel()}
          onFailure={(message) => host.reportVizFailure(message, state.generation)}
          handle={renderHandle}
        />
      ) : null}
      {controls &&
        chart &&
        charts.length > 1 &&
        createPortal(<ChartPicker options={charts} value={chart} onChange={host.pickVizChart} />, toolbarStart)}
      {controls &&
        createPortal(
          <>
            <SaveChart
              kinds={saveKinds(viz)}
              open={saveOpen}
              onOpenChange={(open) => {
                // A new form starts with no outcome of an older save.
                if (open) host.closeVizSave();
                setSaveOpen(open);
              }}
              defaultTitle={typeof vizArgs?.title === 'string' ? vizArgs.title : ''}
              save={vizSave}
              onSave={host.saveViz}
              onSendToChat={sendSaveToChat}
              search={host.searchVizSave}
              onDownloadImage={
                renderState === 'ready' && state.downloads
                  ? () => {
                      const handle = renderHandle.current;
                      if (handle && spec) void host.downloadVizImage(spec, () => handle.toImage());
                    }
                  : undefined
              }
            />
            {/* In each final state, also with no debug (state.46). Before it, its space, so Save does not move. */}
            {renderState ? (
              <DebugReport onDownload={(dataValues) => host.downloadVizReport(spec, dataValues)} />
            ) : (
              <DebugReportPlaceholder />
            )}
          </>,
          toolbarEnd,
        )}
    </McpAppShell>
  );
}

/**
 * Owns one Renderer handle: render once the module loads, update on a new spec, destroy on unmount (renderer.2 to
 * renderer.5). The module loads on first use (loadRenderer), so the other views do not load it. A failed load goes to
 * onLoadError. A failure of render or update is async, so it is thrown on the next render for AppErrorBoundary. A
 * refresh that gives a result ends with update, through a new spec; a failed one with setRefreshed (refresh.5).
 */
function RendererView({
  spec,
  load,
  host,
  onLoadError,
  refresh,
  message,
  toolbarStart,
  toolbarEnd,
  onState,
  onLog,
  logLevel,
  onFailure,
  handle,
}: {
  spec: VizSpec;
  load: () => Promise<Renderer>;
  host: AppHostState;
  onLoadError: (message: string) => void;
  refresh: () => ((request: RefreshRequest) => Promise<{ error: string } | undefined>) | undefined;
  /** Read when the Renderer draws, as refresh. With none, the Renderer shows no Ask in chat (state.20). */
  message: () => ((spec: VizSpec, request: MessageRequest) => void) | undefined;
  /** The element that the Renderer shows at the start of its toolbar (renderer.81). */
  toolbarStart: HTMLElement;
  toolbarEnd: HTMLElement;
  onState: (state: RenderState) => void;
  /** The log of the Renderer, and its lowest level (state.42). */
  onLog: (entry: LogEntry) => void;
  logLevel: LogLevel;
  /** A failed load, render or update, for the model; the banner and AppErrorBoundary show it to the user. */
  onFailure: (message: string) => void;
  /** Holds the handle from render to destroy. */
  handle: MutableRefObject<RenderHandle | null>;
}) {
  const el = useRef<HTMLDivElement>(null);
  // The spec to draw when the module loads, if it changed while the module was loading.
  const latest = useRef(spec);
  const [failure, setFailure] = useState<Error>();
  const fail = (cause: unknown) => {
    const error = cause instanceof Error ? cause : new Error(String(cause));
    onFailure(error.message);
    setFailure(error);
  };

  // Runs once: GrafanaApplication remounts the view for each new result.
  useEffect(() => {
    let destroyed = false;
    load()
      .then(
        ({ render }) => {
          if (destroyed || !el.current) return;
          const onRefresh = refresh();
          const onMessage = message();
          try {
            handle.current = render(el.current, latest.current, {
              onLog,
              logLevel,
              onState,
              ...(onRefresh && {
                onRefresh: (request: RefreshRequest) => {
                  void onRefresh(request).then((failed) => {
                    if (failed) handle.current?.setRefreshed(request.id, false, failed.error || undefined);
                  });
                },
              }),
              // The text names the chart on screen, so it reads the last spec.
              ...(onMessage && { onMessage: (request: MessageRequest) => onMessage(latest.current, request) }),
              toolbarStart,
              toolbarEnd,
            });
            const drawn = handle.current;
            // A mock handle in a unit test can have no toReport; then the context has no chart report.
            if (typeof drawn.toReport === 'function') host.setVizChartReport(() => drawn.toReport());
          } catch (cause) {
            fail(cause);
          }
        },
        (cause: unknown) => {
          if (destroyed) return;
          const message = cause instanceof Error ? cause.message : String(cause);
          onFailure(message);
          onLoadError(message);
        },
      );
    return () => {
      destroyed = true;
      host.setVizChartReport(undefined);
      handle.current?.destroy();
      handle.current = null;
    };
  }, []);

  useEffect(() => {
    latest.current = spec;
    try {
      handle.current?.update(spec);
    } catch (cause) {
      fail(cause);
    }
    // After a pick or a refresh the Renderer draws again. The chart report is of that draw (state.53).
    const abort = new AbortController();
    void waitForVizDraw(el.current, abort.signal).then(() => {
      if (!abort.signal.aborted) host.noteVizDrawn();
    });
    return () => abort.abort();
  }, [spec]);

  if (failure) throw failure;
  return <div ref={el} className={rendererClass} data-testid="viz-renderer" />;
}

const FINAL_VIZ_STATES = new Set(['ready', 'no-data', 'error']);

/**
 * Resolves when the draw after update is complete. A mock Renderer in a unit test sets no data-viz-state, so this
 * resolves at once. A real Renderer sets rendering first, then a final state (state.1). update sets rendering before
 * it returns, so a final state already on el is the draw of this update. The wait stays until that final state, or
 * until a newer spec or unmount aborts it.
 */
export function waitForVizDraw(el: HTMLElement | null, signal?: AbortSignal): Promise<void> {
  if (!el || signal?.aborted) return Promise.resolve();
  const state = () => el.getAttribute('data-viz-state');
  if (!state() || FINAL_VIZ_STATES.has(state() ?? '')) return Promise.resolve();
  return new Promise((resolve) => {
    const finish = () => {
      observer.disconnect();
      signal?.removeEventListener('abort', finish);
      resolve();
    };
    const observer = new MutationObserver(() => {
      if (FINAL_VIZ_STATES.has(state() ?? '')) finish();
    });
    observer.observe(el, { attributes: true, attributeFilter: ['data-viz-state'] });
    signal?.addEventListener('abort', finish);
    if (FINAL_VIZ_STATES.has(state() ?? '')) finish();
  });
}
