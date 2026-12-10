import { ChevronDown } from 'lucide-react';
import {
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { createPortal } from 'react-dom';

import { Button } from './design';
import { getPickerStyles } from './Picker.styles';

export type PickerOption<T extends string> = { value: T; label: string; icon?: ReactNode };

export type PickerProps<T extends string> = {
  /** The accessible name of the list. */
  label: string;
  options: Array<PickerOption<T>>;
  value: T;
  onChange: (value: T) => void;
  /** The accessible name of the trigger; defaults to the label of the value. */
  triggerLabel?: string;
  /** The trigger edge the menu is pinned to. `end` (default) flips to `start` when the menu doesn't fit. */
  align?: 'start' | 'end';
};

/** The space between the trigger and the menu, and between the menu and the edge of the frame (spacing[1]). */
const GAP = 4;

/**
 * The fixed position of the menu, below its trigger. It is pinned to the trigger's right edge, or to its left edge
 * when `align` is `start` or the menu doesn't fit left of the trigger, and it scrolls when it is taller than the room
 * below the trigger. The frame doesn't grow for a fixed menu, so a short chart would otherwise cut it off.
 */
export function placeMenu(
  trigger: Pick<DOMRect, 'left' | 'right' | 'bottom'>,
  menuWidth: number,
  frame: { width: number; height: number },
  align: 'start' | 'end',
): CSSProperties {
  const top = trigger.bottom + GAP;
  const maxHeight = Math.max(frame.height - top - GAP, 0);
  if (align === 'end' && menuWidth <= trigger.right) return { top, right: frame.width - trigger.right, maxHeight };
  return { top, left: Math.max(Math.min(trigger.left, frame.width - menuWidth - GAP), GAP), maxHeight };
}

/** A dropdown of one trigger and a listbox, so a control row in a narrow chat panel stays one button. */
export function Picker<T extends string>({
  label,
  options,
  value,
  onChange,
  triggerLabel,
  align = 'end',
}: PickerProps<T>) {
  const styles = getPickerStyles();
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<CSSProperties>();
  const [colorMode, setColorMode] = useState<string>();
  const wrapperRef = useRef<HTMLDivElement>(null);
  const menuRef = useRef<HTMLUListElement>(null);
  const listId = useId();
  const current = options.find((option) => option.value === value);

  /** Closes the menu; with focus in it, focus returns to the trigger, which is where the menu sits in tab order. */
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) wrapperRef.current?.querySelector('button')?.focus({ preventScroll: true });
  };

  // Dismiss on outside click, scroll or resize, so the menu never strands the user or leaves its trigger.
  useEffect(() => {
    if (!open) return;
    const dismiss = () => setOpen(false);
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!wrapperRef.current?.contains(target) && !menuRef.current?.contains(target)) dismiss();
    };
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Escape') close(menuRef.current?.contains(document.activeElement) ?? false);
    };
    const onScroll = (event: Event) => {
      if (!menuRef.current?.contains(event.target as Node)) dismiss();
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown);
    document.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', dismiss);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true);
      document.removeEventListener('keydown', onKeyDown);
      document.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('resize', dismiss);
    };
  }, [open]);

  // Placed before paint, then focus moves to the chosen option: the menu is at the end of the body, out of tab order.
  useLayoutEffect(() => {
    const menu = menuRef.current;
    const wrapper = wrapperRef.current;
    if (!open || !menu || !wrapper) return;
    const frame = { width: document.documentElement.clientWidth, height: document.documentElement.clientHeight };
    setPosition(placeMenu(wrapper.getBoundingClientRect(), menu.offsetWidth, frame, align));
    // The body is out of the shell, whose color mode switches the tokens of the menu.
    setColorMode(wrapper.closest('[data-color-mode]')?.getAttribute('data-color-mode') ?? undefined);
    const selected = menu.querySelector<HTMLElement>('[aria-selected="true"]') ?? menu.querySelector('[role="option"]');
    selected?.focus({ preventScroll: true });
  }, [open, align]);

  const onMenuKeyDown = (event: KeyboardEvent<HTMLUListElement>) => {
    const items = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('[role="option"]'));
    const at = items.indexOf(document.activeElement as HTMLElement);
    const next = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: items.length - 1 }[event.key];
    if (next !== undefined) {
      event.preventDefault();
      items[(next + items.length) % items.length]?.focus();
    } else if (event.key === 'Tab') {
      // Back on the trigger before the browser moves focus, so Tab continues from the picker's place.
      close(true);
    }
  };

  return (
    <div className={styles.picker} ref={wrapperRef}>
      <Button
        variant="secondary"
        size="xs"
        className={styles.trigger}
        aria-label={triggerLabel}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        onClick={() => setOpen(!open)}
      >
        {current?.icon}
        {current?.label ?? value}
        <ChevronDown size={12} aria-hidden="true" />
      </Button>

      {open &&
        // On the body, so an ancestor that clips its overflow, as the Renderer toolbar, can't hide it.
        createPortal(
          <ul
            ref={menuRef}
            className={styles.menu}
            // Placed in a layout effect, which renders again before paint.
            style={position}
            data-color-mode={colorMode}
            id={listId}
            role="listbox"
            aria-label={label}
            onKeyDown={onMenuKeyDown}
          >
            {options.map((option) => (
              // A listbox holds only options.
              <li key={option.value} role="none">
                <Button
                  variant="ghost"
                  size="xs"
                  className={styles.option}
                  role="option"
                  aria-selected={option.value === value}
                  onClick={() => {
                    onChange(option.value);
                    close(true);
                  }}
                >
                  {option.icon}
                  {option.label}
                </Button>
              </li>
            ))}
          </ul>,
          document.body,
        )}
    </div>
  );
}
