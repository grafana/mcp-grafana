import constants from '@grafana/viz-contract/registry/constants.json';
import registry from '@grafana/viz-contract/registry/messages.json';

import type { MessageRequest } from '@grafana/viz-renderer/standalone';
import type { VizSpec } from './vizSpec';

const MAX_CHARS = constants.maxMessageChars.value;
const MAX_LABELS = constants.maxMessageLabels.value;
const MAX_VALUE_CHARS = constants.maxMessageValueChars.value;
const PATTERNS = new Map(registry.messages.map((m) => [m.code, m.message]));

// state.23 step 1: the characters that do not show and the control characters, but not the joiners of step 2.
export const HIDDEN = new RegExp(
  '(?![\\u200C\\u200D])[' +
    '\\p{Cc}\\p{Cf}\\p{Zl}\\p{Zp}' + // control, format, line and paragraph separator characters
    '\\uFE00-\\uFE0F\\u{E0100}-\\u{E01EF}' + // variation selectors
    '\\u115F\\u1160\\u2800\\u3164\\uFFA0' + // blank letters
    ']',
  'gu',
);
// renderer.32
const ISO = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/;

const isJoiner = (char: string) => char === '\u200C' || char === '\u200D';

/** state.23 step 2: a joiner stays only between two characters that are not joiners. A missing neighbor counts as one. */
export const dropJoiners = (chars: string[]) =>
  chars.filter(
    (char, i) => !isJoiner(char) || !(isJoiner(chars[i - 1] ?? '\u200D') || isJoiner(chars[i + 1] ?? '\u200D')),
  );

/** state.23 steps 1 to 3: a value of the data source with no hidden characters, and cut to maxMessageValueChars. */
export function clean(value: string): string {
  const kept = dropJoiners([...value.replace(HIDDEN, '')]);
  return kept.length > MAX_VALUE_CHARS ? kept.slice(0, MAX_VALUE_CHARS - 1).join('') + '…' : kept.join('');
}

/** state.23 step 4. */
const quote = (value: string) => JSON.stringify(clean(value));

/**
 * The text of the message for a point (state.22 to state.25), or undefined when even the text with no labels is longer
 * than maxMessageChars.
 */
export function vizMessageText(spec: VizSpec, { series, point }: MessageRequest): string | undefined {
  const time = point.xType === 'time' && !!point.xIso && ISO.test(point.xIso);
  let patternKey = 'point-string';
  if (time) {
    patternKey = 'point-time';
  } else if (point.xType === 'number') {
    patternKey = 'point-number';
  }
  const pattern = PATTERNS.get(patternKey)!;

  // The first label of each key after cleaning, then the first maxMessageLabels of them.
  const labels = new Map<string, string>();
  for (const [key, value] of Object.entries(series.labels)) {
    const k = clean(key);
    if (!labels.has(k)) labels.set(k, clean(value));
  }
  const pairs = [...labels].slice(0, MAX_LABELS).map(([k, v]) => `${JSON.stringify(k)}:${JSON.stringify(v)}`);

  const values: Record<string, string> = {
    series: quote(series.name),
    refId: series.refId === undefined ? 'null' : quote(series.refId),
    x: quote(point.x),
    y: quote(point.y),
    xIso: time ? point.xIso! : '',
    chart: quote(spec.panel.title || spec.panel.type),
    from: new Date(spec.data.range.from).toISOString(),
    to: new Date(spec.data.range.to).toISOString(),
  };
  // One pass, so a placeholder in a value stays as it is.
  const fill = (count: number) =>
    pattern.replace(/<(\w+)>/g, (match, name: string) =>
      name === 'labels' ? `{${pairs.slice(0, count).join(',')}}` : (values[name] ?? match),
    );
  // state.25: remove labels from the end until the text fits. Lengths are in code points.
  for (let count = pairs.length; count >= 0; count--) {
    const text = fill(count);
    if ([...text].length <= MAX_CHARS) return text;
  }
  return undefined;
}

const MAX_QUERY_CHARS = constants.maxQueryMessageChars.value;
// state.35: a lone surrogate goes before state.23, because a language can write it in more than one way.
const LONE_SURROGATE = /\p{Cs}/gu;

/** state.39: step 1 of state.23 removes nothing from the JSON text of the string, and step 2 nothing from the string. */
function shows(value: string): boolean {
  const json = JSON.stringify(value);
  const chars = [...value];
  return json.replace(HIDDEN, '') === json && dropJoiners(chars).length === chars.length;
}

/** state.39: each key and each string of a value of the targets shows. */
function showsAll(value: unknown): boolean {
  if (typeof value === 'string') return shows(value);
  if (typeof value !== 'object' || value === null) return true;
  return Object.entries(value).every(([key, item]) => (Array.isArray(value) || shows(key)) && showsAll(item));
}

/**
 * The text of Ask in chat for the queries (state.39), or undefined when there is no control: no array of targets or
 * no string uid (state.38), a character that does not show (state.39), or a text longer than maxQueryMessageChars
 * (state.40). The targets and the uid are the tool arguments of the model, so they go in as they are.
 */
export function vizQueryMessageText(spec: VizSpec): string | undefined {
  const { targets, datasource } = spec.panel as { targets?: unknown; datasource?: { uid?: unknown } };
  if (!Array.isArray(targets) || typeof datasource?.uid !== 'string') return undefined;
  if (!shows(datasource.uid) || !showsAll(targets)) return undefined;
  const values: Record<string, string> = {
    queries: JSON.stringify(spec.panel.targets),
    datasource: JSON.stringify(spec.panel.datasource.uid),
    chart: quote((spec.panel.title || spec.panel.type).replace(LONE_SURROGATE, '')),
    from: new Date(spec.data.range.from).toISOString(),
    to: new Date(spec.data.range.to).toISOString(),
  };
  // One pass, so a placeholder in a value stays as it is.
  const text = PATTERNS.get('query')!.replace(/<(\w+)>/g, (match, name: string) => values[name] ?? match);
  return [...text].length <= MAX_QUERY_CHARS ? text : undefined;
}
