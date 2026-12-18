export type PayloadChannel = 'structuredContent' | 'text' | 'oversized' | 'none';

/**
 * The view budget caps text fallback decoding. Past it the tool sends no
 * structuredContent, and the text fallback must not draw the result anyway.
 */
export const MAX_VIEW_BYTES = 1 << 20;

/**
 * Pull the tool payload out of a result, whichever channel the host delivered.
 *
 * Hosts differ: `ui/panel-viewer` reads `content`, the trace app reads
 * `structuredContent`, and some hosts strip `structuredContent`, `_meta`, and
 * resource blocks before the iframe sees them, leaving only `text` blocks.
 * Trying the structured channel first and falling back to JSON in a text block
 * works on both without the app needing to know which host it is in.
 *
 * Also reports which channel carried the payload, so a render failure says
 * *why* rather than looking identical to "still waiting".
 */
export function extractToolPayload(response: unknown): { payload: unknown; channel: PayloadChannel } {
  const none = { payload: undefined, channel: 'none' as const };
  if (!response || typeof response !== 'object') return none;
  const result = response as {
    structuredContent?: unknown;
    content?: Array<{ type?: string; text?: string }>;
  };

  if (result.structuredContent && typeof result.structuredContent === 'object') {
    return { payload: result.structuredContent, channel: 'structuredContent' };
  }

  for (const item of result.content ?? []) {
    if (item?.type !== 'text' || typeof item.text !== 'string') continue;
    const text = item.text.trim();
    // Cheap guard so we do not attempt JSON.parse on prose.
    if (!text.startsWith('{') && !text.startsWith('[')) continue;
    if (new TextEncoder().encode(text).length > MAX_VIEW_BYTES) return { payload: undefined, channel: 'oversized' };
    try {
      return { payload: JSON.parse(text), channel: 'text' };
    } catch {
      // Not the payload block; keep looking.
    }
  }

  return none;
}
