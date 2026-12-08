import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { Picker, placeMenu } from '../src/Picker';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const options = [
  { value: 'a', label: 'Alpha' },
  { value: 'b', label: 'Beta' },
  { value: 'c', label: 'Gamma' },
];

function renderPicker(onChange = vi.fn()) {
  render(<Picker label="Letters" options={options} value="b" onChange={onChange} />);
  return { onChange, trigger: screen.getByRole('button', { name: 'Beta' }) };
}

describe('placeMenu', () => {
  // A 40px wide trigger whose bottom is at 30px, in an 800 by 400 frame.
  const frame = { width: 800, height: 400 };
  const trigger = (right: number) => ({ left: right - 40, right, bottom: 30 });

  it.each([
    { name: 'pins to the right edge with room on the left', right: 600, width: 160, align: 'end', at: { right: 200 } },
    { name: 'pins to the left edge with no room on the left', right: 100, width: 160, align: 'end', at: { left: 60 } },
    { name: 'pins a wide menu to the left edge', right: 200, width: 240, align: 'end', at: { left: 160 } },
    { name: 'pins a start-aligned menu to the left edge', right: 600, width: 160, align: 'start', at: { left: 560 } },
    { name: 'keeps a start-aligned menu inside the frame', right: 760, width: 160, align: 'start', at: { left: 636 } },
  ] as const)('$name', ({ right, width, align, at }) => {
    expect(placeMenu(trigger(right), width, frame, align)).toEqual({ top: 34, maxHeight: 362, ...at });
  });

  it('caps the height to the room below the trigger, never below zero', () => {
    expect(placeMenu(trigger(600), 160, { width: 800, height: 200 }, 'end').maxHeight).toBe(162);
    expect(placeMenu(trigger(600), 160, { width: 800, height: 20 }, 'end').maxHeight).toBe(0);
  });
});

describe('Picker', () => {
  it('places the open menu from the trigger', () => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ left: 60, right: 100, bottom: 30 } as DOMRect);
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(160);
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(800);
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(400);
    fireEvent.click(renderPicker().trigger);
    const { top, left, right, maxHeight } = screen.getByRole('listbox', { name: 'Letters' }).style;
    expect({ top, left, right, maxHeight }).toEqual({ top: '34px', left: '60px', right: '', maxHeight: '362px' });
  });

  it('shows the menu outside an ancestor that clips its overflow, as the Renderer toolbar', () => {
    render(
      <div style={{ overflow: 'hidden' }} data-testid="clip">
        <Picker label="Letters" options={options} value="a" onChange={() => {}} />
      </div>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Alpha' }));
    const list = screen.getByRole('listbox', { name: 'Letters' });
    expect(screen.getByTestId('clip').contains(list)).toBe(false);
  });

  it('picks with a click, closes and returns focus to the trigger', () => {
    const { onChange, trigger } = renderPicker();
    fireEvent.click(trigger);
    const gamma = screen.getByRole('option', { name: 'Gamma' });
    fireEvent.pointerDown(gamma);
    fireEvent.click(gamma);
    expect(onChange).toHaveBeenCalledWith('c');
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it('focuses the chosen option on open and moves with the arrow, Home and End keys, wrapping around', () => {
    fireEvent.click(renderPicker().trigger);
    const list = screen.getByRole('listbox', { name: 'Letters' });
    const option = (name: string) => screen.getByRole('option', { name });
    expect(document.activeElement).toBe(option('Beta'));
    fireEvent.keyDown(list, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(option('Gamma'));
    fireEvent.keyDown(list, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(option('Alpha'));
    fireEvent.keyDown(list, { key: 'ArrowUp' });
    expect(document.activeElement).toBe(option('Gamma'));
    fireEvent.keyDown(list, { key: 'Home' });
    expect(document.activeElement).toBe(option('Alpha'));
    fireEvent.keyDown(list, { key: 'End' });
    expect(document.activeElement).toBe(option('Gamma'));
  });

  it.each(['Escape', 'Tab'])('closes on %s from the menu and returns focus to the trigger', (key) => {
    const { onChange, trigger } = renderPicker();
    fireEvent.click(trigger);
    fireEvent.keyDown(screen.getByRole('option', { name: 'Beta' }), { key });
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(document.activeElement).toBe(trigger);
    expect(onChange).not.toHaveBeenCalled();
  });

  it.each([
    ['a click outside', () => fireEvent.pointerDown(document.body)],
    ['a scroll of the page', () => fireEvent.scroll(document)],
    ['a resize', () => fireEvent(window, new Event('resize'))],
  ])('closes on %s', (_, dismiss) => {
    fireEvent.click(renderPicker().trigger);
    expect(document.body.contains(screen.getByRole('listbox', { name: 'Letters' }))).toBe(true);
    dismiss();
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('stays open on a scroll of the menu itself', () => {
    fireEvent.click(renderPicker().trigger);
    const list = screen.getByRole('listbox', { name: 'Letters' });
    fireEvent.scroll(list);
    expect(document.body.contains(list)).toBe(true);
  });
});
