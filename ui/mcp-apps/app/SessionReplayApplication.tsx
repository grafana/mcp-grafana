import '@grafana/rrweb-replay/dist/style.css';
import { Replayer } from '@grafana/rrweb-replay';
import { ReplayerEvents, type eventWithTime, type viewportResizeDimension } from '@grafana/rrweb-types';
import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { Button, LoadingIndicator } from '../src/design';
import { McpAppShell } from '../src/McpAppShell';
import type { AppHostState } from './appHostState';

/** Spike: the manifest that get_session_replay returns, plus how to fetch one segment. */
export type ReplayManifest = {
  appId: number;
  sessionId: string;
  recordingId: string;
  segments: { id: number }[];
};

const SPEEDS = [1, 2, 4, 8];

/** Fit the recorded viewport inside the container, as the Session Replay app does. */
function fit(container: HTMLElement, wrapper: HTMLElement, frame: { width: number; height: number }) {
  const { width, height } = container.getBoundingClientRect();
  wrapper.style.transform = `scale(${Math.min(width / frame.width, height / frame.height)})`;
}

export function SessionReplayApplication({ host }: { host: AppHostState }) {
  const state = useSyncExternalStore(host.subscribe, host.getSnapshot, host.getSnapshot);
  const manifest = state.replay;
  const stageRef = useRef<HTMLDivElement>(null);
  const [events, setEvents] = useState<eventWithTime[]>();
  const [progress, setProgress] = useState('');
  const [failure, setFailure] = useState<string>();

  // Load every segment, one tool call each, so no single tool result carries the whole recording.
  useEffect(() => {
    if (!manifest) return;
    let cancelled = false;
    setEvents(undefined);
    setFailure(undefined);
    (async () => {
      const all: eventWithTime[] = [];
      for (const [index, segment] of manifest.segments.entries()) {
        setProgress(`Loading recording ${index + 1} of ${manifest.segments.length}…`);
        const response = await host.callTool('get_session_replay_segment', {
          app_id: manifest.appId,
          faro_session_id: manifest.sessionId,
          recording_id: manifest.recordingId,
          segment_id: segment.id,
        });
        const segmentEvents = (response.structuredContent as { events?: eventWithTime[] } | undefined)?.events;
        if (response.isError || !segmentEvents) throw new Error(`Segment ${segment.id} could not be loaded.`);
        all.push(...segmentEvents);
        if (cancelled) return;
      }
      all.sort((a, b) => a.timestamp - b.timestamp);
      if (!cancelled) setEvents(all);
    })().catch((error: unknown) => !cancelled && setFailure(error instanceof Error ? error.message : String(error)));
    return () => { cancelled = true; };
  }, [manifest, host]);

  const [replayer, setReplayer] = useState<Replayer>();
  const [playing, setPlaying] = useState(false);
  const [speed, setSpeed] = useState(1);
  const [time, setTime] = useState(0);
  const [total, setTotal] = useState(0);

  useEffect(() => {
    const stage = stageRef.current;
    if (!stage || !events || events.length < 2) return;
    let instance: Replayer;
    try {
      instance = new Replayer(events, { root: stage, speed: 1, maxSpeed: 8, skipInactive: false, useVirtualDom: false, mouseTail: false });
    } catch (error) {
      setFailure(error instanceof Error ? error.message : 'The replayer could not start.');
      return;
    }
    instance.iframe.setAttribute('tabindex', '-1');
    // The recorded viewport is larger than the stage: centre its layout box and scale it around the centre.
    Object.assign(instance.wrapper.style, { flexShrink: '0', transformOrigin: 'center center' });
    let frame: { width: number; height: number } | undefined;
    const apply = () => frame && fit(stage, instance.wrapper, frame);
    instance.on(ReplayerEvents.Resize, (dimension) => { frame = dimension as viewportResizeDimension; apply(); });
    instance.on(ReplayerEvents.Finish, () => setPlaying(false));
    const observer = new ResizeObserver(apply);
    observer.observe(stage);
    setTotal(instance.getMetaData().totalTime);
    setReplayer(instance);
    instance.play();
    setPlaying(true);
    return () => { observer.disconnect(); instance.destroy(); setReplayer(undefined); };
  }, [events]);

  useEffect(() => {
    if (!replayer || !playing) return;
    let raf = 0;
    const tick = () => { setTime(replayer.getCurrentTime()); raf = requestAnimationFrame(tick); };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [replayer, playing]);

  const toggle = () => {
    if (!replayer) return;
    if (playing) { replayer.pause(); setPlaying(false); } else { replayer.play(replayer.getCurrentTime()); setPlaying(true); }
  };
  const seek = (ms: number) => {
    if (!replayer) return;
    setTime(ms);
    if (playing) replayer.play(ms); else replayer.pause(ms);
  };
  const cycleSpeed = () => {
    const next = SPEEDS[(SPEEDS.indexOf(speed) + 1) % SPEEDS.length];
    replayer?.setConfig({ speed: next });
    setSpeed(next);
  };

  const error = failure ?? (state.isError ? state.status : undefined);
  return (
    <McpAppShell
      product="Grafana"
      colorMode={state.colorMode}
      layout="wide"
      density="compact"
      summary={{ label: 'Session replay', title: manifest ? `Session ${manifest.sessionId}` : 'Loading session…' }}
      feedback={error ? { tone: 'error', message: error } : undefined}
    >
      {!error && !replayer && <div role="status" aria-label="Loading session replay"><LoadingIndicator />{progress}</div>}
      <div ref={stageRef} data-testid="replay-stage" style={{ height: 420, overflow: 'hidden', position: 'relative', background: '#111', display: replayer ? 'flex' : 'none', alignItems: 'center', justifyContent: 'center' }} />
      {replayer && (
        <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginTop: 8 }}>
          <Button size="xs" onClick={toggle}>{playing ? 'Pause' : 'Play'}</Button>
          <input aria-label="Seek" type="range" min={0} max={total} value={Math.min(time, total)} style={{ flex: 1 }} onChange={(e) => seek(Number(e.target.value))} />
          <span>{(time / 1000).toFixed(0)}s / {(total / 1000).toFixed(0)}s</span>
          <Button size="xs" variant="ghost" onClick={cycleSpeed}>{speed}x</Button>
        </div>
      )}
    </McpAppShell>
  );
}
