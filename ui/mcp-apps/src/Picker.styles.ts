import { css } from '@emotion/css';
import { getDesignTokens } from './design';

/** Styles for `Picker`, per the package's styles-factory convention. */
export const getPickerStyles = () => {
  const {
    primitives: { borderRadius, borderWidth, spacing, typography },
    semantic: { colors },
  } = getDesignTokens();

  return {
    picker: css({ position: 'relative' }),

    /** On the body, placed by the Picker from its trigger, so it takes the shell's type and color itself. */
    menu: css({
      position: 'fixed',
      zIndex: 1000,
      fontFamily: typography.fontFamily.ui,
      color: colors.surface.foreground,
      // Picker caps its height to the room below the trigger.
      overflowY: 'auto',
      minWidth: 160,
      // A chat panel can be very narrow; never overflow it.
      maxWidth: `calc(100vw - ${spacing[3]})`,
      margin: 0,
      padding: spacing[1],
      listStyle: 'none',
      borderRadius: borderRadius.md,
      border: `${borderWidth.thin} solid ${colors.line.border}`,
      background: colors.surface.background,
      boxShadow: '0 4px 16px rgb(0 0 0 / 12%)',
    }),

    /** A ghost Button, stretched to a full-width menu row. */
    option: css({
      width: '100%',
      justifyContent: 'flex-start',
      '&[aria-selected="true"]': { background: colors.interactive.accent },
    }),
  };
};
