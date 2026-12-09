import { useSyncExternalStore } from 'react';
import { LoadingIndicator } from '../src/design';
import { McpAppShell } from '../src/McpAppShell';
import { RenderErrorApp } from '../src/errortracking/RenderErrorApp';
import type { AppHostState } from './appHostState';

export function ErrorApplication({ host }: { host: AppHostState }) {
  const state = useSyncExternalStore(host.subscribe, host.getSnapshot, host.getSnapshot);
  if (state.trackedError) {
    return <RenderErrorApp result={state.trackedError} colorMode={state.colorMode} />;
  }
  return (
    <McpAppShell
      product="Grafana Error Tracking"
      colorMode={state.colorMode}
      density="compact"
      summary={{ label: 'Error', title: state.isError ? 'Error unavailable' : 'Loading error…' }}
      feedback={state.isError ? { tone: 'error', message: state.status } : undefined}
    >
      {!state.isError && <div role="status" aria-label="Loading error"><LoadingIndicator /></div>}
    </McpAppShell>
  );
}
