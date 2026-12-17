import { useEffect, useSyncExternalStore } from 'react';
import type { AppHostState } from './appHostState';
import { AppErrorBoundary } from './AppErrorBoundary';
import { TraceApplication } from './TraceApplication';
import { VizApplication } from './VizApplication';

export function GrafanaApplication({ host }: { host: AppHostState }) {
  const state = useSyncExternalStore(host.subscribe, host.getSnapshot, host.getSnapshot);
  useEffect(() => () => host.close(), [host]);
  const showTrace = state.toolName !== 'query_datasource' && (state.toolName === 'get_tempo_trace' || state.trace);
  return (
    <AppErrorBoundary key={state.generation} label="Grafana App" colorMode={state.colorMode}>
      {showTrace ? <TraceApplication host={host} /> : <VizApplication host={host} />}
    </AppErrorBoundary>
  );
}
