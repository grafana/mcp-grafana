import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { createPortal } from 'react-dom';

import type { MessageRequest, RefreshRequest, RenderHandle, RenderState } from '../renderer/renderer.js';
import { type McpAppFeedback, McpAppShell } from '../src/McpAppShell';
import { QueryBlock, type QueryBlockQuery } from '../src/QueryBlock';
import '../styles.css';
import type { AppHostState } from './appHostState';
import { ChartPicker } from './ChartPicker';
import { VizMessageError } from './VizMessageError';
import { vizQueryMessageText } from './vizMessage';
import { queryMeta } from './queryMeta';
import type { Renderer } from './loadRenderer';
import { buildVizSpec, shownChart, type VizArgs, type VizSpec, vizCharts } from './vizSpec';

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

/** Draws the result of query_datasource with the viz contract Renderer. */
export function VizApplication({ host }: { host: AppHostState }) {
  const state = useSyncExternalStore(host.subscribe, host.getSnapshot, host.getSnapshot);
  const { viz, vizArgs, vizNotices, vizChart, vizMessage, colorMode, timeZone } = state;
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
  // state.38, state.40: Ask in chat for the queries, when the Host takes text and the text fits.
  const askQuery = useMemo(
    () => (spec && state.messages && vizQueryMessageText(spec) !== undefined ? () => host.askVizQuery(spec) : undefined),
    [host, spec, state.messages],
  );
  const messageFeedback: McpAppFeedback | undefined = !vizMessage
    ? undefined
    : 'sending' in vizMessage
      ? { tone: 'info', message: 'Sending to the chat…' }
      : {
          tone: 'error',
          message: <VizMessageError {...vizMessage} />,
          action: { label: 'Close', onClick: host.closeVizMessage },
        };
  // A failed load of the Renderer. GrafanaApplication remounts this view for each new result, which clears it.
  const [loadFailure, setLoadFailure] = useState<string>();
  // The start of the Renderer toolbar (renderer.81): the picker shares the row of the time controls. It goes with each
  // render, also with no picker: a refresh can bring alternatives, and an empty slot takes no height (renderer.82).
  const [toolbarStart] = useState(() => document.createElement('div'));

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
      feedback={
        state.isError
          ? { tone: 'error', message: state.status }
          : loadFailure
            ? { tone: 'error', message: loadFailure }
            : vizArgs && !viz
              ? { tone: 'info', message: state.status }
              : messageFeedback
      }
    >
      {vizArgs && (
        <QueryBlock
          datasource={vizArgs.datasourceUid}
          queries={queries}
          meta={meta}
          onAsk={askQuery}
          askBusy={!!vizMessage && 'sending' in vizMessage}
        />
      )}
      {spec && !loadFailure ? (
        <RendererView
          spec={spec}
          load={host.loadRenderer}
          onLoadError={setLoadFailure}
          // Read when the Renderer draws: the load waits for the handshake, so serverTools is known by then. With no
          // server tool calls a refresh cannot run, so the Renderer shows no Refresh or time picker (refresh.1).
          refresh={() => (host.getSnapshot().serverTools ? host.refreshViz : undefined)}
          message={() => (host.getSnapshot().messages ? host.askVizPoint : undefined)}
          toolbarStart={toolbarStart}
          // GrafanaApplication remounts this view for each call, so the generation is the one of this spec.
          onState={(renderState) => host.reportVizState(renderState, state.generation)}
          onFailure={(message) => host.reportVizFailure(message, state.generation)}
        />
      ) : null}
      {chart &&
        charts.length > 1 &&
        !state.isError &&
        !loadFailure &&
        createPortal(<ChartPicker options={charts} value={chart} onChange={host.pickVizChart} />, toolbarStart)}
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
  onLoadError,
  refresh,
  message,
  toolbarStart,
  onState,
  onFailure,
}: {
  spec: VizSpec;
  load: () => Promise<Renderer>;
  onLoadError: (message: string) => void;
  refresh: () => ((request: RefreshRequest) => Promise<{ error: string } | undefined>) | undefined;
  /** Read when the Renderer draws, as refresh. With none, the Renderer shows no Ask in chat (state.20). */
  message: () => ((spec: VizSpec, request: MessageRequest) => void) | undefined;
  /** The element that the Renderer shows at the start of its toolbar (renderer.81). */
  toolbarStart: HTMLElement;
  onState: (state: RenderState) => void;
  /** A failed load, render or update, for the model; the banner and AppErrorBoundary show it to the user. */
  onFailure: (message: string) => void;
}) {
  const el = useRef<HTMLDivElement>(null);
  const handle = useRef<RenderHandle | null>(null);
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
            });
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
  }, [spec]);

  if (failure) throw failure;
  return <div ref={el} data-testid="viz-renderer" />;
}
