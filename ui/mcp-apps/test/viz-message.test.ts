import { describe, expect, it } from 'vitest';

import type { MessageRequest } from '@grafana/viz-renderer/standalone';
import { vizMessageText, vizQueryMessageText } from '../app/vizMessage';
import { readVizFixture, vizMessageFixtureSets, vizQueryMessageFixtureSets } from './vizFixtures';

type MessageCase = { description: string; request: MessageRequest; text: string | null };

// fixtures.15: the text of each case of message.json, or no message when text is null.
describe.each(vizMessageFixtureSets)('vizMessageText: %s', (set) => {
  const spec = readVizFixture(set, 'spec.json');
  const cases: MessageCase[] = readVizFixture(set, 'message.json').cases;
  it.each(cases)('$description', ({ request, text }) => {
    expect(vizMessageText(spec, request) ?? null).toBe(text);
  });
});

// fixtures.45: the text of Ask in chat for the queries.
describe('vizQueryMessageText', () => {
  it('has fixture sets', () => {
    expect(vizQueryMessageFixtureSets.length).toBeGreaterThan(0);
  });

  it.each(vizQueryMessageFixtureSets)('%s', (set) => {
    expect(vizQueryMessageText(readVizFixture(set, 'spec.json'))).toBe(readVizFixture(set, 'query-message.json').text);
  });

  it('gives no text past maxQueryMessageChars (state.40)', () => {
    const spec = readVizFixture('message-no-title', 'spec.json');
    const long = { ...spec, panel: { ...spec.panel, targets: [{ refId: 'A', expr: 'x'.repeat(4000) }] } };
    expect(vizQueryMessageText(long)).toBeUndefined();
  });

  // state.39: a character that state.23 would remove hides the control; an escape of JSON.stringify does not.
  const spec = readVizFixture('message-no-title', 'spec.json');
  const withPanel = (panel: object) => vizQueryMessageText({ ...spec, panel: { ...spec.panel, ...panel } });
  const withTarget = (target: object) => withPanel({ targets: [{ refId: 'A', ...target }] });

  it.each([
    ['a direction mark in a string', { expr: 'up\u202E' }],
    ['a zero-width space in a key', { 'ex\u200Bpr': 'up' }],
    ['a run of joiners', { expr: 'a\u200D\u200Db' }],
    ['a joiner at the end', { expr: 'up\u200D' }],
    ['U+007F', { expr: 'up\u007F' }],
    ['a string in a nested object', { model: { filters: [{ value: 'a\u2066b' }] } }],
  ])('gives no text for %s in the targets', (_, target) => {
    expect(withTarget(target)).toBeUndefined();
  });

  it('gives no text for a hidden character in the uid', () => {
    expect(withPanel({ datasource: { ...spec.panel.datasource, uid: 'prom\u007F' } })).toBeUndefined();
  });

  it('gives no text with no array of targets or no string uid (state.38)', () => {
    expect(withPanel({ targets: undefined })).toBeUndefined();
    expect(withPanel({ datasource: {} })).toBeUndefined();
  });

  it('gives a text for a line break, which JSON.stringify escapes, and a joiner between two characters', () => {
    expect(withTarget({ expr: 'sum(up)\n by (job)', legend: '👩\u200D💻' })).toContain('sum(up)\\n by (job)');
  });
});
