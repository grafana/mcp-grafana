import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { COPY_RESULT_MS, QueryBlock } from '../src/QueryBlock';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const queries = [
  { refId: 'A', text: 'sum by (handler) (\n  rate(http_requests_total[5m])\n)' },
  { refId: 'B', text: 'up' },
];

/** Stubs the Clipboard API with `writeText`, and document.execCommand, which jsdom does not have. */
function stubClipboard(writeText: (text: string) => Promise<void>, execCommand = vi.fn(() => false)) {
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn(writeText) } });
  Object.defineProperty(document, 'execCommand', { value: execCommand, configurable: true });
  return { writeText: navigator.clipboard.writeText, execCommand };
}

describe('QueryBlock', () => {
  it('shows only the datasource collapsed, and each query as written when expanded', () => {
    render(<QueryBlock datasource="prometheus" queries={queries} />);
    const block = screen.getByRole('region', { name: 'Query' });
    expect(block.textContent).toContain('prometheus');
    expect(block.textContent).not.toContain('rate(http_requests_total[5m])');
    expect(block.querySelector('pre')).toBeNull();

    const toggle = screen.getByRole('button', { name: 'Expand query' });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(toggle);
    expect(screen.getByRole('button', { name: 'Collapse query' }).getAttribute('aria-expanded')).toBe('true');
    expect([...block.querySelectorAll('pre')].map((pre) => pre.textContent)).toEqual([
      'sum by (handler) (\n  rate(http_requests_total[5m])\n)',
      'up',
    ]);
    expect(screen.getByText('A')).toBeTruthy();
    expect(screen.getByText('B')).toBeTruthy();
  });

  it('shows the optional timestamp next to the datasource in both collapsed and expanded states', () => {
    render(<QueryBlock datasource="prometheus" queries={queries} timestamp="Queried on 2026-10-14 15:30:05" />);
    expect(screen.getByText('Queried on 2026-10-14 15:30:05')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Expand query' }));
    expect(screen.getAllByText('Queried on 2026-10-14 15:30:05')).toHaveLength(1);
  });

  it('shows the data source in the chip, with its own tooltip when given', () => {
    render(<QueryBlock datasource="Prometheus" datasourceTitle="prom-uid" queries={queries} />);
    expect(screen.getByTitle('prom-uid').textContent).toBe('Prometheus');
  });

  it('shows the meta line under the expanded queries only', () => {
    render(<QueryBlock datasource="prometheus" queries={queries} meta="Last 1 hour · 2 series" />);
    expect(screen.queryByText('Last 1 hour · 2 series')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Expand query' }));
    expect(screen.getByText('Last 1 hour · 2 series')).toBeTruthy();
  });

  it('shows no refId for a single query', () => {
    render(<QueryBlock datasource="prometheus" queries={[{ refId: 'A', text: 'up' }]} />);
    fireEvent.click(screen.getByRole('button', { name: 'Expand query' }));
    expect(screen.queryByText('A')).toBeNull();
  });

  it('shows each query when refIds are repeated or missing', () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {});
    render(
      <QueryBlock
        datasource="prometheus"
        queries={[
          { refId: 'A', text: 'up' },
          { refId: 'A', text: 'down' },
          { refId: '', text: 'sideways' },
        ]}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Expand query' }));
    expect([...document.querySelectorAll('pre')].map((pre) => pre.textContent)).toEqual(['up', 'down', 'sideways']);
    expect(screen.getAllByText('A')).toHaveLength(2);
    expect(errors).not.toHaveBeenCalled();
  });

  it('copies all queries, then shows Copy again', async () => {
    vi.useFakeTimers();
    const { writeText } = stubClipboard(() => Promise.resolve());
    render(<QueryBlock datasource="prometheus" queries={queries} />);
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Copy' })));

    expect(writeText).toHaveBeenCalledWith('sum by (handler) (\n  rate(http_requests_total[5m])\n)\n\nup');
    expect(screen.getByRole('button', { name: 'Query copied' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toBe('Query copied');
    act(() => vi.advanceTimersByTime(COPY_RESULT_MS));
    expect(screen.getByRole('button', { name: 'Copy' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toBe('');
  });

  it('copies through a text area when the host blocks the Clipboard API', async () => {
    const { execCommand } = stubClipboard(() => Promise.reject(new Error('blocked')), vi.fn(() => true));
    const focus = vi.spyOn(HTMLTextAreaElement.prototype, 'focus');
    render(<QueryBlock datasource="prometheus" queries={[{ refId: 'A', text: 'up' }]} />);
    const copy = screen.getByRole('button', { name: 'Copy' });
    copy.focus();
    await act(async () => fireEvent.click(copy));

    expect(execCommand).toHaveBeenCalledWith('copy');
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
    expect(screen.getByRole('button', { name: 'Query copied' })).toBe(document.activeElement);
    expect(document.querySelector('textarea')).toBeNull();
  });

  it('says so when it cannot copy', async () => {
    stubClipboard(() => Promise.reject(new Error('blocked')));
    render(<QueryBlock datasource="prometheus" queries={[{ refId: 'A', text: 'up' }]} />);
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Copy' })));
    expect(screen.getByRole('status').textContent).toBe('Could not copy the query');
  });
});

describe('QueryBlock Ask in chat', () => {
  it('shows Ask in chat only with onAsk, and calls it on a click', () => {
    const onAsk = vi.fn();
    const { rerender } = render(<QueryBlock datasource="prometheus" queries={queries} />);
    expect(screen.queryByRole('button', { name: 'Explain' })).toBeNull();
    rerender(<QueryBlock datasource="prometheus" queries={queries} onAsk={onAsk} />);
    fireEvent.click(screen.getByRole('button', { name: 'Explain' }));
    expect(onAsk).toHaveBeenCalledTimes(1);
  });

  it('turns Ask in chat off while busy', () => {
    const onAsk = vi.fn();
    render(<QueryBlock datasource="prometheus" queries={queries} onAsk={onAsk} askBusy />);
    const ask = screen.getByRole<HTMLButtonElement>('button', { name: 'Explain' });
    expect(ask.disabled).toBe(true);
    fireEvent.click(ask);
    expect(onAsk).not.toHaveBeenCalled();
  });
});
