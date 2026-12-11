import type { App } from '@modelcontextprotocol/ext-apps';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { GrafanaApplication } from '../app/GrafanaApplication';
import { createAppHostState } from '../app/appHostState';
import { parseErrorResult } from '../app/parseErrorResult';

afterEach(cleanup);
const result = {
  id: 141,
  projectName: 'shop-api',
  exceptionType: 'KeyError',
  message: "'hoodie'",
  eventCount: 97,
  firstSeen: '2026-12-06T14:02:00Z',
  lastSeen: '2026-12-08T09:41:00Z',
  latestEvent: { frames: [{ filename: 'shop/catalog.py', function: 'get_price', lineno: 42, inApp: true }] },
};
function view(structuredContent: unknown) {
  const app = {
    connect: vi.fn(async () => {
      app.ontoolinput?.({ arguments: { toolName: 'error_tracking_errors_read', arguments: { operation: 'inspect', error_id: 141 } } });
      await app.ontoolresult?.({ content: [], structuredContent });
    }),
    close: vi.fn(async () => {}),
    getHostContext: () => ({ theme: 'dark' }),
    getHostCapabilities: () => ({}),
  } as unknown as App;
  return <GrafanaApplication host={createAppHostState(app)} />;
}
describe('error host bridge', () => {
  it('shows the error of an error_tracking_errors_read result', async () => {
    render(view(result));
    expect(await screen.findByRole('heading', { level: 1, name: 'KeyError' })).toBeTruthy();
  });
  it('explains that raw data remains available when the result is not an error', async () => {
    render(view({ errors: [] }));
    expect((await screen.findByRole('alert')).textContent).toContain('Interactive view unavailable; data remains available in the tool output.');
  });
  it('rejects malformed errors and frames', () => {
    expect(parseErrorResult(result)).toEqual(result);
    expect(parseErrorResult({ ...result, latestEvent: undefined })).toEqual({ ...result, latestEvent: undefined });
    expect(parseErrorResult({ ...result, eventCount: '97' })).toBeUndefined();
    expect(parseErrorResult({ ...result, latestEvent: { frames: [{ lineno: '42' }] } })).toBeUndefined();
  });
});
