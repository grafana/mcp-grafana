import constants from '@grafana/viz-contract/registry/constants.json';

import { clean, dropJoiners, HIDDEN } from './vizMessage';

/** The level of a log entry, from the lowest to the highest (tool.61). */
export type LogLevel = 'debug' | 'info' | 'warn' | 'error';

/** An entry of onLog of the Renderer (renderer-api.d.ts of the contract; the pinned Renderer has no onLog yet). */
export type LogEntry = {
  time: number;
  level: LogLevel;
  message: string;
  fields?: Record<string, string | number | boolean>;
};

const LEVELS: LogLevel[] = ['debug', 'info', 'warn', 'error'];
const MAX_ENTRIES = constants.maxLogEntries.value;
const MAX_ENTRY_CHARS = constants.maxLogEntryChars.value;
const MAX_CONTEXT_CHARS = constants.maxDebugContextChars.value;

/** state.23 steps 1 and 2: a text with no hidden characters, not cut. */
export const visible = (text: string) => dropJoiners([...text.replace(HIDDEN, '')]).join('');

/** A quoted value of logfmt (tool.61). */
const quoted = (text: string) => `"${text.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;

/** A value of logfmt, quoted if it has a space, a quote or a = (tool.61). */
const value = (text: string) => (text === '' || /[\s"=]/.test(text) ? quoted(text) : text);

/** The key of a field, with only the characters of a logfmt key. */
const key = (text: string) => text.replace(/[^\w.-]/g, '_') || '_';

const cut = (entry: string) => {
  const chars = [...entry];
  return chars.length > MAX_ENTRY_CHARS ? chars.slice(0, MAX_ENTRY_CHARS - 1).join('') + '…' : entry;
};

export type VizLog = {
  /** Adds an entry of the App (part app). Callers pass no value of the data (tool.62). */
  app: (level: LogLevel, message: string, fields?: LogEntry['fields']) => void;
  /** Adds an entry of onLog of the Renderer (part renderer), with the steps of state.23 (state.43). */
  renderer: (entry: LogEntry) => void;
  /** The entries, oldest first. */
  entries: () => string[];
};

/**
 * The log of the App (state.43): the entries of the Renderer and of the App, in memory only, at most maxLogEntries of
 * maxLogEntryChars. With debug false, entries of the App below warn are not kept (state.44).
 */
export function createVizLog(debug: () => boolean, now: () => number = Date.now): VizLog {
  const list: string[] = [];
  const push = (part: 'app' | 'renderer', time: number, level: LogLevel, message: string, fields: string[]) => {
    const ts = new Date(Number.isFinite(time) ? time : now()).toISOString();
    const entry = [`ts=${ts}`, `level=${level}`, `part=${part}`, `msg=${quoted(message)}`, ...fields].join(' ');
    if (list.length >= MAX_ENTRIES) list.shift();
    list.push(cut(entry));
  };
  const pairs = (fields: LogEntry['fields'] = {}, data: boolean) =>
    Object.entries(fields).map(([k, v]) =>
      typeof v === 'string' ? `${key(k)}=${data ? quoted(clean(v)) : value(visible(v))}` : `${key(k)}=${v}`,
    );
  return {
    app: (level, message, fields) => {
      if (!debug() && LEVELS.indexOf(level) < LEVELS.indexOf('warn')) return;
      push('app', now(), level, visible(message), pairs(fields, false));
    },
    renderer: (entry) => {
      const level = LEVELS.includes(entry.level) ? entry.level : 'info';
      push('renderer', entry.time, level, visible(String(entry.message ?? '')), pairs(entry.fields, true));
    },
    entries: () => [...list],
  };
}

/**
 * The entries for the model context (state.45): the newest ones whose text, with a line break between two, is at
 * most maxDebugContextChars code points.
 */
export function debugContextLines(entries: string[]): string[] {
  const kept: string[] = [];
  let length = 0;
  for (let i = entries.length - 1; i >= 0; i--) {
    const add = [...entries[i]].length + (kept.length > 0 ? 1 : 0);
    if (length + add > MAX_CONTEXT_CHARS) break;
    kept.unshift(entries[i]);
    length += add;
  }
  return kept;
}

/** The logLevel of render (state.42). */
export const vizLogLevel = (debug: boolean): LogLevel => (debug ? 'debug' : 'warn');
