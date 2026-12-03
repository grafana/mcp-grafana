import { css } from '@emotion/css';
import { Save } from 'lucide-react';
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
import type { SaveSearchHit, SaveTarget } from './vizSave';

/** The wait after the last key of a search before the App calls the search tool. */
const SEARCH_DELAY_MS = 250;

const getStyles = () => {
  const {
    primitives: { borderRadius, borderWidth, spacing, typography },
    semantic: { colors },
  } = getDesignTokens();
  const input = {
    width: '100%',
    boxSizing: 'border-box' as const,
    padding: `${spacing[1]} ${spacing[2]}`,
    font: 'inherit',
    color: colors.surface.foreground,
    background: colors.surface.background,
    border: `${borderWidth.thin} solid ${colors.line.input}`,
    borderRadius: borderRadius.sm,
  };
  return {
    // On the body, as the menu of Picker, so the Renderer toolbar cannot cut it.
    form: css({
      position: 'fixed',
      zIndex: 1000,
      display: 'flex',
      flexDirection: 'column',
      gap: spacing[2],
      width: 280,
      maxWidth: `calc(100vw - ${spacing[3]})`,
      overflowY: 'auto',
      boxSizing: 'border-box',
      padding: spacing[3],
      fontFamily: typography.fontFamily.ui,
      fontSize: typography.fontSize.ui.sm,
      color: colors.surface.foreground,
      background: colors.surface.background,
      border: `${borderWidth.thin} solid ${colors.line.border}`,
      borderRadius: borderRadius.md,
      boxShadow: '0 4px 16px rgb(0 0 0 / 12%)',
    }),
    heading: css({ margin: 0, fontSize: typography.fontSize.ui.md, fontWeight: typography.fontWeight.semibold }),
    kinds: css({ display: 'flex', flexWrap: 'wrap', gap: spacing[3], margin: 0, padding: 0, border: 0 }),
    kind: css({ display: 'inline-flex', alignItems: 'center', gap: spacing[1], whiteSpace: 'nowrap' }),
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

type Search = (kind: 'dashboard' | 'folder', query: string) => Promise<SaveSearchHit[]>;

/**
 * A search of dashboards or folders as a listbox of hits (save.47). `none` is a first option with no UID, for the root
 * folder. Only the answer of the last search shows.
 */
function SearchList({
  kind,
  label,
  none,
  value,
  onChange,
  search,
}: {
  kind: 'dashboard' | 'folder';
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
      {failure ? (
        <p className={styles.error}>{failure}</p>
      ) : !hits ? (
        <p className={styles.status}>Searching…</p>
      ) : hits.length === 0 ? (
        <p className={styles.status}>No {label.toLowerCase()} found.</p>
      ) : null}
    </div>
  );
}

/**
 * The Save control of the App (save.46) and the form of a save (save.47). The control shows only when the save of the
 * last tool result is available (save.58). An open form stays open when that value goes false, and the control goes
 * when the form closes. The form stays open after a tool error, and closes after a save (save.50, save.52).
 */
export function SaveChart({
  available,
  open,
  onOpenChange,
  defaultTitle,
  save,
  onSave,
  onSendToChat,
  search,
}: {
  available: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The title of a new dashboard, before the user types one. */
  defaultTitle: string;
  save: AppHostSnapshot['vizSave'];
  onSave: (target: SaveTarget) => Promise<boolean>;
  /** Sends a refused save to the chat (save.53). With none, the form shows no control for it. */
  onSendToChat?: () => void;
  search: Search;
}) {
  const styles = getStyles();
  const wrapperRef = useRef<HTMLDivElement>(null);
  const formRef = useRef<HTMLFormElement>(null);
  const headingId = useId();
  const [position, setPosition] = useState<CSSProperties>();
  const [colorMode, setColorMode] = useState<string>();
  const [kind, setKind] = useState<'new' | 'existing'>('new');
  const [title, setTitle] = useState(defaultTitle);
  const [folderUid, setFolderUid] = useState<string>();
  const [dashboardUid, setDashboardUid] = useState<string>();
  const saving = !!save?.saving;
  // The target of the last submit. The chat text of a refused save holds it, so Send to chat shows only for it.
  const [submitted, setSubmitted] = useState<string>();

  // Placed before paint, below the control, and again when the frame changes size.
  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      const wrapper = wrapperRef.current;
      const form = formRef.current;
      if (!wrapper || !form) return;
      const frame = { width: document.documentElement.clientWidth, height: document.documentElement.clientHeight };
      setPosition(placeMenu(wrapper.getBoundingClientRect(), form.offsetWidth, frame, 'start'));
    };
    place();
    // The body is out of the shell, whose color mode switches the tokens of the form.
    setColorMode(wrapperRef.current?.closest('[data-color-mode]')?.getAttribute('data-color-mode') ?? undefined);
    // The first field to type in: the title of a new dashboard.
    formRef.current?.querySelector<HTMLElement>('input:not([type="radio"])')?.focus({ preventScroll: true });
    window.addEventListener('resize', place);
    return () => window.removeEventListener('resize', place);
  }, [open]);

  if (!available && !open) return null;

  const close = () => {
    onOpenChange(false);
    wrapperRef.current?.querySelector('button')?.focus({ preventScroll: true });
  };
  const target: SaveTarget | undefined =
    kind === 'existing'
      ? dashboardUid
        ? { dashboardUid }
        : undefined
      : title.trim()
        ? { title: title.trim(), ...(folderUid ? { folderUid } : {}) }
        : undefined;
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

  return (
    <div ref={wrapperRef}>
      <Button
        type="button"
        variant="secondary"
        size="xs"
        // The look of the picker trigger, which the Renderer toolbar would reset.
        className={getPickerStyles().trigger}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => (open ? close() : onOpenChange(true))}
      >
        <Save size={12} aria-hidden="true" />
        Save
      </Button>
      {open &&
        createPortal(
          <form
            ref={formRef}
            className={styles.form}
            style={position}
            data-color-mode={colorMode}
            role="dialog"
            aria-labelledby={headingId}
            onSubmit={submit}
            onKeyDown={onKeyDown}
          >
            <h2 id={headingId} className={styles.heading}>
              Save to a dashboard
            </h2>
            <fieldset className={styles.kinds}>
              <legend className={styles.hidden}>Dashboard</legend>
              <label className={styles.kind}>
                <input type="radio" name="kind" checked={kind === 'new'} onChange={() => setKind('new')} />
                New dashboard
              </label>
              <label className={styles.kind}>
                <input type="radio" name="kind" checked={kind === 'existing'} onChange={() => setKind('existing')} />
                Existing dashboard
              </label>
            </fieldset>
            {kind === 'new' ? (
              <>
                <label className={styles.field}>
                  Title
                  <input className={styles.input} value={title} onChange={(event) => setTitle(event.target.value)} />
                </label>
                <SearchList
                  kind="folder"
                  label="Folders"
                  none="Dashboards (no folder)"
                  value={folderUid}
                  onChange={setFolderUid}
                  search={search}
                />
              </>
            ) : (
              <SearchList
                kind="dashboard"
                label="Dashboards"
                value={dashboardUid}
                onChange={setDashboardUid}
                search={search}
              />
            )}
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
          </form>,
          document.body,
        )}
    </div>
  );
}
