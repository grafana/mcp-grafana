import { css } from '@emotion/css';
import { Bug, Info } from 'lucide-react';
import { type CSSProperties, type KeyboardEvent, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';

import { Button, getDesignTokens } from '../src/design';
import { placeMenu } from '../src/Picker';
import { getPickerStyles } from '../src/Picker.styles';

const buildStyles = () => {
  const {
    primitives: { borderRadius, borderWidth, spacing, typography },
    semantic: { colors },
  } = getDesignTokens();
  return {
    // On the body, as the form of Save, so the Renderer toolbar cannot cut it.
    dialog: css({
      position: 'fixed',
      zIndex: 1000,
      display: 'flex',
      flexDirection: 'column',
      gap: spacing[2],
      width: 300,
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
    header: css({ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: spacing[1] }),
    heading: css({ margin: 0, fontSize: typography.fontSize.ui.md, fontWeight: typography.fontWeight.semibold }),
    text: css({ margin: 0 }),
    info: css({
      display: 'inline-flex',
      padding: 0,
      border: 'none',
      background: 'none',
      color: colors.surface.foreground,
      opacity: 0.7,
      cursor: 'help',
      '&:hover, &:focus-visible': { opacity: 1 },
      '&:hover + [role="tooltip"], &:focus-visible + [role="tooltip"]': { display: 'block' },
    }),
    // In the flow, not absolute: the dialog scrolls, so a tall tooltip on a narrow panel is never cut.
    tooltip: css({
      display: 'none',
      flexBasis: '100%',
      boxSizing: 'border-box',
      padding: `${spacing[1]} ${spacing[2]}`,
      borderRadius: borderRadius.sm,
      fontSize: typography.fontSize.ui.xs,
      lineHeight: 1.4,
      color: colors.surface.background,
      background: colors.surface.foreground,
      pointerEvents: 'none',
    }),
    check: css({ display: 'flex', alignItems: 'center', gap: spacing[1] }),
    box: css({
      width: '100%',
      boxSizing: 'border-box',
      fontFamily: typography.fontFamily.monospace,
      fontSize: typography.fontSize.ui.sm,
      resize: 'vertical',
    }),
    actions: css({ display: 'flex', justifyContent: 'flex-end', gap: spacing[1] }),
  };
};

/**
 * Download debug report (state.46 to state.51). Before the download the user can read what the file has in the info
 * tooltip (state.50), and only the user turns on Include data values, off for each new report (state.49). With no
 * download, the report shows in a text box that the user cannot edit, with the text selected.
 */
export function DebugReport({ onDownload }: { onDownload: (dataValues: boolean) => Promise<{ text?: string }> }) {
  const styles = buildStyles();
  const wrapperRef = useRef<HTMLDivElement>(null);
  const dialogRef = useRef<HTMLDivElement>(null);
  const boxRef = useRef<HTMLTextAreaElement>(null);
  // Counts the opens and closes of the dialog, so a late download result does not change a newer dialog.
  const sessionRef = useRef(0);
  const headingId = useId();
  const tooltipId = useId();
  const [open, setOpen] = useState(false);
  const [dataValues, setDataValues] = useState(false);
  const [busy, setBusy] = useState(false);
  const [text, setText] = useState<string>();
  const [position, setPosition] = useState<CSSProperties>();
  const [colorMode, setColorMode] = useState<string>();

  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      const wrapper = wrapperRef.current;
      const dialog = dialogRef.current;
      if (!wrapper || !dialog) return;
      const frame = { width: document.documentElement.clientWidth, height: document.documentElement.clientHeight };
      setPosition(placeMenu(wrapper.getBoundingClientRect(), dialog.offsetWidth, frame, 'start'));
    };
    place();
    setColorMode(wrapperRef.current?.closest('[data-color-mode]')?.getAttribute('data-color-mode') ?? undefined);
    // Focus moves into the dialog, as in the form of Save, so Escape and Tab work from the keyboard.
    if (!dialogRef.current?.contains(document.activeElement)) {
      dialogRef.current?.querySelector<HTMLElement>('input')?.focus({ preventScroll: true });
    }
    window.addEventListener('resize', place);
    return () => window.removeEventListener('resize', place);
  }, [open, text]);

  useEffect(() => boxRef.current?.select(), [text]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: PointerEvent) => {
      const at = event.target as Node;
      if (!wrapperRef.current?.contains(at) && !dialogRef.current?.contains(at)) {
        sessionRef.current++;
        setOpen(false);
      }
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    return () => document.removeEventListener('pointerdown', onPointerDown, true);
  }, [open]);

  const show = () => {
    // Each new report starts with no data values and no text box.
    setDataValues(false);
    setText(undefined);
    setBusy(false);
    sessionRef.current++;
    setOpen(true);
  };
  const close = () => {
    sessionRef.current++;
    setOpen(false);
    wrapperRef.current?.querySelector('button')?.focus({ preventScroll: true });
  };
  const download = () => {
    if (busy) return;
    setBusy(true);
    const session = sessionRef.current;
    void onDownload(dataValues)
      .then((result) => {
        if (session !== sessionRef.current) return;
        if (result.text === undefined) close();
        else setText(result.text);
      })
      .finally(() => {
        if (session === sessionRef.current) setBusy(false);
      });
  };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Escape') close();
  };

  const dialog = (
    <div
      ref={dialogRef}
      className={styles.dialog}
      style={position}
      data-color-mode={colorMode}
      role="dialog"
      aria-labelledby={headingId}
      onKeyDown={onKeyDown}
    >
      <div className={styles.header}>
        <h2 id={headingId} className={styles.heading}>
          Debug report
        </h2>
        <button type="button" className={styles.info} aria-label="What the file has" aria-describedby={tooltipId}>
          <Info size={14} aria-hidden="true" />
        </button>
        <span id={tooltipId} role="tooltip" className={styles.tooltip}>
          The file has the Grafana address (it can name your Cloud stack), the query, and the data source's labels and
          their values (they can name hosts, namespaces or customers).
        </span>
      </div>
      <p className={styles.text}>Check the file before you share it publicly.</p>
      <label className={styles.check}>
        <input
          type="checkbox"
          checked={dataValues}
          disabled={busy}
          onChange={(event) => {
            // The shown text was built with the old choice.
            setDataValues(event.target.checked);
            setText(undefined);
          }}
        />
        Include data values
      </label>
      {text !== undefined && (
        <textarea ref={boxRef} className={styles.box} readOnly rows={8} value={text} aria-label="Debug report text" />
      )}
      <div className={styles.actions}>
        <Button type="button" variant="ghost" size="xs" onClick={close}>
          Close
        </Button>
        <Button type="button" size="xs" aria-disabled={busy || undefined} aria-busy={busy || undefined} onClick={download}>
          Download
        </Button>
      </div>
    </div>
  );

  return (
    <div ref={wrapperRef}>
      <Button
        type="button"
        variant="secondary"
        size="xs"
        className={getPickerStyles().trigger}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label="Download debug report"
        title="Download debug report"
        onClick={() => (open ? close() : show())}
      >
        <Bug size={12} aria-hidden="true" />
      </Button>
      {open && createPortal(dialog, document.body)}
    </div>
  );
}
