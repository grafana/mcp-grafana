import { describe, expect, it } from 'vitest';

import type { MessageRequest } from '../renderer/renderer.js';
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

// fixtures.42: the text of Ask in chat for the queries.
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
});
