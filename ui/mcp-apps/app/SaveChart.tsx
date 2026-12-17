import { css } from '@emotion/css';
import { ChevronLeft, ImageDown, LayoutGrid, NotebookPen, Save } from 'lucide-react';
import {
  type CSSProperties,
  type FormEvent,
  type KeyboardEvent,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { createPortal } from 'react-dom';

import { Button, getDesignTokens } from '../src/design';
import { placeMenu } from '../src/Picker';
import { getPickerStyles } from '../src/Picker.styles';
import type { AppHostSnapshot } from './appHostState';
import type { SaveKind, SaveSearchHit, SaveSearchKind, SaveTarget } from './vizSave';

/** The wait after the last key of a search before the App calls the search tool. */
const SEARCH_DELAY_MS = 250;

const buildStyles = () => {
  const {
    primitives: { borderRadius, borderWidth, colors: palette, spacing, typography },
    semantic: { colors },
  } = getDesignTokens();
  const input = {
    width: '100%',
    boxSizing: 'border-box' as const,
    padding: `0 ${spacing[2]}`,
    minHeight: 28,
    fontFamily: typography.fontFamily.ui,
    fontSize: typography.fontSize.ui.md,
    lineHeight: '22px',
    color: 'var(--mcp-field-text)',
    background: 'var(--mcp-field-background)',
    border: `${borderWidth.thin} solid var(--mcp-field-border)`,
    borderRadius: borderRadius.md,
    '&:hover': { borderColor: 'var(--mcp-field-border-hover)' },
    '&::placeholder': { color: 'var(--mcp-field-placeholder)', opacity: 1 },
    '&:focus': {
      outline: '2px dotted transparent',
      outlineOffset: 2,
      boxShadow: '0 0 0 2px var(--mcp-field-focus-gap), 0 0 0 3px var(--mcp-field-focus)',
    },
  };
  const popover = {
    position: 'fixed' as const,
    zIndex: 1000,
    display: 'flex',
    flexDirection: 'column' as const,
    maxWidth: `calc(100vw - ${spacing[3]})`,
    boxSizing: 'border-box' as const,
    fontFamily: typography.fontFamily.ui,
    fontSize: typography.fontSize.ui.sm,
    color: colors.surface.foreground,
    background: colors.surface.background,
    border: `${borderWidth.thin} solid ${colors.line.border}`,
    borderRadius: borderRadius.md,
    boxShadow: '0 4px 16px rgb(0 0 0 / 12%)',
  };
  return {
    // On the body, as the menu of Picker, so the Renderer toolbar cannot cut it.
    form: css({ ...popover, gap: spacing[2], width: 280, overflowY: 'auto', padding: spacing[3] }),
    menu: css({ ...popover, minWidth: 160, padding: spacing[1] }),
    menuItem: css({ width: '100%', justifyContent: 'flex-start', gap: spacing[2] }),
    divider: css({ height: 1, margin: `${spacing[1]} 0`, background: colors.line.border, border: 0 }),
    heading: css({
      display: 'flex',
      alignItems: 'center',
      gap: spacing[1],
      margin: 0,
      fontSize: typography.fontSize.ui.md,
      fontWeight: typography.fontWeight.semibold,
    }),
    back: css({ marginLeft: `calc(-1 * ${spacing[1]})`, padding: 2 }),
    // A button group of native radios, so the arrow keys and assistive technology work as for a radio group.
    kinds: css({
      display: 'flex',
      alignSelf: 'flex-start',
      gap: 2,
      margin: 0,
      padding: 2,
      border: `${borderWidth.thin} solid ${colors.line.border}`,
      borderRadius: borderRadius.sm,
    }),
    kind: css({
      position: 'relative',
      padding: `2px ${spacing[2]}`,
      border: `${borderWidth.thin} solid transparent`,
      borderRadius: borderRadius.xs,
      color: colors.interactive.mutedForeground,
      whiteSpace: 'nowrap',
      cursor: 'pointer',
      '&:hover': { color: colors.surface.foreground },
      '&:has(input:checked)': {
        color: palette.brandOrange[400],
        background: colors.interactive.muted,
        borderColor: palette.brandOrange[400],
      },
      '[data-color-mode="light"] &:has(input:checked)': {
        color: palette.brandOrange[700],
        borderColor: palette.brandOrange[700],
      },
      '&:has(input:focus-visible)': { outline: `${borderWidth.medium} solid ${colors.line.ring}`, outlineOffset: 1 },
    }),
    kindInput: css({ position: 'absolute', inset: 0, margin: 0, opacity: 0, cursor: 'pointer' }),
    // Named for assistive technology only; the heading names the form on screen.
    hidden: css({ position: 'absolute', width: 1, height: 1, overflow: 'hidden', clipPath: 'inset(50%)' }),
    field: css({ display: 'flex', flexDirection: 'column', gap: spacing[1] }),
    input: css(input),
    list: css({
      maxHeight: 132,
      overflowY: 'auto',
      margin: 0,
      padding: 0,
      listStyle: 'none',
      border: `${borderWidth.thin} solid ${colors.line.border}`,
      borderRadius: borderRadius.sm,
    }),
    option: css({
      width: '100%',
      justifyContent: 'space-between',
      borderRadius: 0,
      '&[aria-selected="true"]': { background: colors.interactive.accent },
    }),
    folder: css({ color: colors.interactive.mutedForeground, overflow: 'hidden', textOverflow: 'ellipsis' }),
    status: css({ margin: 0, color: colors.interactive.mutedForeground }),
    error: css({ margin: 0, color: colors.status.destructiveSubtleForeground }),
    actions: css({ display: 'flex', justifyContent: 'flex-end', gap: spacing[2] }),
  };
};

// The tokens are static, so the classes are the same for every render: build them once.
let cachedStyles: ReturnType<typeof buildStyles> | undefined;
const getStyles = () => (cachedStyles ??= buildStyles());

type Search = (kind: SaveSearchKind, query: string) => Promise<SaveSearchHit[]>;

const TARGETS: Record<SaveKind, { label: string; icon: typeof Save }> = {
  dashboard: { label: 'To dashboard', icon: LayoutGrid },
  notebook: { label: 'To notebook', icon: NotebookPen },
};

/** The menu of targets, or the form of one. */
type Step = 'menu' | SaveKind;

/**
 * A search of dashboards, folders or notebooks as a listbox of hits (save.47). `none` is a first option with no UID,
 * for the root folder. Only the answer of the last search shows.
 */
function SearchList({
  kind,
  label,
  none,
  value,
  onChange,
  search,
}: {
  kind: SaveSearchKind;
  label: string;
  none?: string;
  value?: string;
  onChange: (uid: string | undefined) => void;
  search: Search;
}) {
  const styles = getStyles();
  const [query, setQuery] = useState('');
  const [hits, setHits] = useState<SaveSearchHit[]>();
  const [failure, setFailure] = useState<string>();
  const last = useRef(0);

  useEffect(() => {
    const id = ++last.current;
    const timer = setTimeout(() => {
      search(kind, query.trim()).then(
        (found) => {
          if (id !== last.current) return;
          setHits(found);
          setFailure(undefined);
        },
        (cause: unknown) => {
          if (id !== last.current) return;
          setHits(undefined);
          setFailure(cause instanceof Error ? cause.message : String(cause));
        },
      );
    }, SEARCH_DELAY_MS);
    return () => clearTimeout(timer);
  }, [kind, query, search]);

  const options = [...(none ? [{ uid: '', title: none }] : []), ...(hits ?? [])];
  return (
    <div className={styles.field}>
      <input
        className={styles.input}
        type="search"
        aria-label={`Search ${label.toLowerCase()}`}
        placeholder={`Search ${label.toLowerCase()}`}
        value={query}
        onChange={(event) => {
          setQuery(event.target.value);
          // A new search hides the pick, so it no longer holds.
          onChange(undefined);
        }}
        // The search runs as the user types; Enter would submit the form.
        onKeyDown={(event) => event.key === 'Enter' && event.preventDefault()}
      />
      <ul className={styles.list} role="listbox" aria-label={label}>
        {options.map((hit) => (
          <li key={hit.uid} role="none">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className={styles.option}
              role="option"
              aria-selected={(value ?? '') === hit.uid}
              onClick={() => onChange(hit.uid || undefined)}
            >
              {hit.title}
              {hit.folderTitle && <span className={styles.folder}>{hit.folderTitle}</span>}
            </Button>
          </li>
        ))}
      </ul>
      {failure && <p className={styles.error}>{failure}</p>}
      {!failure && !hits && <p className={styles.status}>Searching…</p>}
      {!failure && hits?.length === 0 && <p className={styles.status}>No {label.toLowerCase()} found.</p>}
    </div>
  );
}

/**
 * The Save control of the App (save.46) and the form of a save (save.47). The control shows only when the save of the
 * last tool result is available (save.58). With more than one target, it opens a menu of them first, and the form of a
 * target has a way back to it. An open form stays open when the targets go, and the control goes when the form
 * closes. The form stays open after a tool error, and closes after a save (save.50, save.52).
 */
export function SaveChart({
  kinds,
  open,
  onOpenChange,
  defaultTitle,
  save,
  onSave,
  onSendToChat,
  search,
  onDownloadImage,
}: {
  /** The targets the user can save to (save.58). */
  kinds: SaveKind[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The title of a new dashboard or notebook, before the user types one. */
  defaultTitle: string;
  save: AppHostSnapshot['vizSave'];
  onSave: (target: SaveTarget) => Promise<boolean>;
  /** Sends a refused save to the chat (save.53). With none, the form shows no control for it. */
  onSendToChat?: () => void;
  search: Search;
  /** Downloads the chart as a PNG. With it, Save always opens the menu, which ends with this entry. */
  onDownloadImage?: () => void;
}) {
  const styles = getStyles();
  const wrapperRef = useRef<HTMLDivElement>(null);
  const popoverRef = useRef<HTMLElement>(null);
  const headingId = useId();
  const [position, setPosition] = useState<CSSProperties>();
  const [colorMode, setColorMode] = useState<string>();
  const [kind, setKind] = useState<'new' | 'existing'>('new');
  const [title, setTitle] = useState(defaultTitle);
  const [folderUid, setFolderUid] = useState<string>();
  const [dashboardUid, setDashboardUid] = useState<string>();
  const [notebookUid, setNotebookUid] = useState<string>();
  const saving = !!save?.saving;
  // The target of the last submit. The chat text of a refused save holds it, so Send to chat shows only for it.
  const [submitted, setSubmitted] = useState<string>();
  const hasMenu = kinds.length > 1 || !!onDownloadImage;
  const firstStep: Step = hasMenu ? 'menu' : (kinds[0] ?? 'dashboard');
  const [step, setStep] = useState<Step>(firstStep);
  // Each open starts at the first step.
  const [wasOpen, setWasOpen] = useState(open);
  if (wasOpen !== open) {
    setWasOpen(open);
    if (open) setStep(firstStep);
  }

  // Placed before paint, below the control, and again when the frame changes size or the step changes.
  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      const wrapper = wrapperRef.current;
      const popover = popoverRef.current;
      if (!wrapper || !popover) return;
      const frame = { width: document.documentElement.clientWidth, height: document.documentElement.clientHeight };
      setPosition(placeMenu(wrapper.getBoundingClientRect(), popover.offsetWidth, frame, 'start'));
    };
    place();
    // The body is out of the shell, whose color mode switches the tokens of the form.
    setColorMode(wrapperRef.current?.closest('[data-color-mode]')?.getAttribute('data-color-mode') ?? undefined);
    // The first target of the menu, or the first field to type in: the title of a new dashboard or notebook.
    popoverRef.current
      ?.querySelector<HTMLElement>('[role="menuitem"], input:not([type="radio"])')
      ?.focus({ preventScroll: true });
    window.addEventListener('resize', place);
    return () => window.removeEventListener('resize', place);
  }, [open, step]);

  // Dismiss every step on outside pointerdown without consuming the click or moving focus.
  // Capture runs before Renderer handlers can stop propagation; draft state survives dismissal.
  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: PointerEvent) => {
      const at = event.target as Node;
      if (!wrapperRef.current?.contains(at) && !popoverRef.current?.contains(at)) onOpenChange(false);
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    return () => document.removeEventListener('pointerdown', onPointerDown, true);
  }, [open, step, onOpenChange]);

  // A menu that lost its last entry, as Download as PNG when the chart leaves the ready state, closes.
  const emptyMenu = open && step === 'menu' && kinds.length === 0 && !onDownloadImage;
  useEffect(() => {
    if (emptyMenu) onOpenChange(false);
  }, [emptyMenu, onOpenChange]);

  if (kinds.length === 0 && !onDownloadImage && (!open || emptyMenu)) return null;

  const close = () => {
    onOpenChange(false);
    wrapperRef.current?.querySelector('button')?.focus({ preventScroll: true });
  };
  const notebook = step === 'notebook';
  const noun = notebook ? 'notebook' : 'dashboard';
  let target: SaveTarget | undefined;
  if (kind === 'existing') {
    if (notebook) {
      target = notebookUid ? { notebookUid } : undefined;
    } else {
      target = dashboardUid ? { dashboardUid } : undefined;
    }
  } else {
    const trimmed = title.trim();
    if (trimmed) {
      target = notebook ? { notebookTitle: trimmed } : { title: trimmed, ...(folderUid ? { folderUid } : {}) };
    }
  }
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!target || saving) return;
    setSubmitted(JSON.stringify(target));
    void onSave(target).then((saved) => {
      if (saved) onOpenChange(false);
    });
  };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Escape') close();
  };
  const onMenuKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    const items = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('[role="menuitem"]'));
    const at = items.indexOf(document.activeElement as HTMLElement);
    const next = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: items.length - 1 }[event.key];
    if (next !== undefined) {
      event.preventDefault();
      items[(next + items.length) % items.length]?.focus();
    } else if (event.key === 'Escape' || event.key === 'Tab') {
      if (event.key === 'Tab') event.preventDefault();
      close();
    }
  };

  const menu = (
    <div
      ref={(node) => {
        popoverRef.current = node;
      }}
      className={styles.menu}
      style={position}
      data-color-mode={colorMode}
      role="menu"
      aria-label="Save to"
      onKeyDown={onMenuKeyDown}
    >
      {kinds.map((k) => {
        const { label, icon: Icon } = TARGETS[k];
        return (
          <Button
            key={k}
            type="button"
            variant="ghost"
            size="xs"
            className={styles.menuItem}
            role="menuitem"
            onClick={() => setStep(k)}
          >
            <Icon size={14} aria-hidden="true" />
            {label}
          </Button>
        );
      })}
      {onDownloadImage && kinds.length > 0 && <hr className={styles.divider} />}
      {onDownloadImage && (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className={styles.menuItem}
          role="menuitem"
          onClick={() => {
            close();
            onDownloadImage();
          }}
        >
          <ImageDown size={14} aria-hidden="true" />
          Download as PNG
        </Button>
      )}
    </div>
  );

  const form = (
    <form
      ref={(node) => {
        popoverRef.current = node;
      }}
      className={styles.form}
      style={position}
      data-color-mode={colorMode}
      role="dialog"
      aria-labelledby={headingId}
      onSubmit={submit}
      onKeyDown={onKeyDown}
    >
      <h2 id={headingId} className={styles.heading}>
        {hasMenu && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className={styles.back}
            aria-label="Back to the targets"
            onClick={() => setStep('menu')}
          >
            <ChevronLeft size={14} aria-hidden="true" />
          </Button>
        )}
        Save to a {noun}
      </h2>
      <fieldset className={styles.kinds}>
        <legend className={styles.hidden}>{notebook ? 'Notebook' : 'Dashboard'}</legend>
        <label className={styles.kind}>
          <input
            className={styles.kindInput}
            type="radio"
            name="kind"
            checked={kind === 'new'}
            onChange={() => setKind('new')}
          />
          New {noun}
        </label>
        <label className={styles.kind}>
          <input
            className={styles.kindInput}
            type="radio"
            name="kind"
            checked={kind === 'existing'}
            onChange={() => setKind('existing')}
          />
          Existing {noun}
        </label>
      </fieldset>
      {kind === 'new' && (
        <>
          <label className={styles.field}>
            Title
            <input className={styles.input} value={title} onChange={(event) => setTitle(event.target.value)} />
          </label>
          {!notebook && (
            <SearchList
              kind="folder"
              label="Folders"
              none="Dashboards (no folder)"
              value={folderUid}
              onChange={setFolderUid}
              search={search}
            />
          )}
        </>
      )}
      {kind === 'existing' &&
        (notebook ? (
          <SearchList kind="notebook" label="Notebooks" value={notebookUid} onChange={setNotebookUid} search={search} />
        ) : (
          <SearchList kind="dashboard" label="Dashboards" value={dashboardUid} onChange={setDashboardUid} search={search} />
        ))}
      {save?.error && (
        <p className={styles.error} role="alert">
          {save.error}
        </p>
      )}
      {onSendToChat && submitted === JSON.stringify(target) && (
        <Button
          type="button"
          variant="secondary"
          size="xs"
          onClick={() => {
            onSendToChat();
            onOpenChange(false);
          }}
        >
          Send to chat
        </Button>
      )}
      <div className={styles.actions}>
        <Button type="button" variant="ghost" size="xs" onClick={close}>
          Cancel
        </Button>
        <Button
          type="submit"
          size="xs"
          disabled={!target}
          aria-disabled={saving || undefined}
          aria-busy={saving || undefined}
        >
          {saving ? 'Saving…' : 'Save'}
        </Button>
      </div>
    </form>
  );

  return (
    <div ref={wrapperRef}>
      <Button
        type="button"
        variant="secondary"
        size="xs"
        // The look of the picker trigger, which the Renderer toolbar would reset.
        className={getPickerStyles().trigger}
        aria-haspopup={hasMenu ? 'menu' : 'dialog'}
        aria-expanded={open}
        onClick={() => (open ? close() : onOpenChange(true))}
      >
        <Save size={12} aria-hidden="true" />
        Save
      </Button>
      {open && createPortal(step === 'menu' ? menu : form, document.body)}
    </div>
  );
}
