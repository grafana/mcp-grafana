import { describe, expect, it } from 'vitest';
import { extractToolPayload, MAX_VIEW_BYTES } from '../app/toolPayload';

describe('extractToolPayload', () => {
  it('prefers structuredContent when the host provides it', () => {
    const payload = { data: [] };
    expect(extractToolPayload({ structuredContent: payload, content: [] })).toEqual({
      payload,
      channel: 'structuredContent',
    });
  });

  it('falls back to JSON in a text block, for hosts that strip structuredContent', () => {
    const result = {
      content: [
        { type: 'text', text: 'Query returned 1 series.' },
        { type: 'text', text: JSON.stringify({ data: [] }) },
      ],
    };
    const { payload, channel } = extractToolPayload(result);
    expect(channel).toBe('text');
    expect(payload).toEqual({ data: [] });
  });

  it('honours the server view budget on the text fallback', () => {
    // Past the budget the server omits structuredContent; the text block still
    // carries the JSON for the model, and must not be drawn anyway.
    const huge = JSON.stringify({ data: [], padding: 'x'.repeat(MAX_VIEW_BYTES) });
    expect(extractToolPayload({ content: [{ type: 'text', text: huge }] })).toEqual({
      payload: undefined,
      channel: 'oversized',
    });
  });

  it('ignores prose and unparseable blocks rather than throwing', () => {
    const none = { payload: undefined, channel: 'none' };
    expect(extractToolPayload({ content: [{ type: 'text', text: 'no payload here' }] })).toEqual(none);
    expect(extractToolPayload({ content: [{ type: 'text', text: '{ not json' }] })).toEqual(none);
    expect(extractToolPayload({ content: [{ type: 'image', text: undefined }] })).toEqual(none);
    expect(extractToolPayload(undefined)).toEqual(none);
    expect(extractToolPayload('nope')).toEqual(none);
  });
});
