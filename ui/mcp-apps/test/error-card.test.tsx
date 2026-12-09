import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { ErrorCard } from '../src/errortracking/ErrorCard';
import { trackedError } from '../preview/errorFixture';

afterEach(cleanup);

describe('ErrorCard', () => {
  it('lists the frames of the latest event in order', () => {
    render(<ErrorCard result={trackedError} />);
    const frames = within(screen.getByRole('list', { name: 'Stack frames' })).getAllByRole('listitem');
    expect(frames.map((frame) => frame.textContent)).toEqual([
      'shop/catalog.py:42get_price',
      'shop/orders.py:18create_order',
      'shop/app.py:77checkout',
      'flask/app.py:865dispatch_request',
    ]);
  });
  it('says so when the latest event has no stack trace', () => {
    render(<ErrorCard result={{ ...trackedError, latestEvent: undefined }} />);
    expect(screen.getByText('The latest event has no stack trace.')).toBeTruthy();
    expect(screen.queryByRole('list', { name: 'Stack frames' })).toBeNull();
  });
});
