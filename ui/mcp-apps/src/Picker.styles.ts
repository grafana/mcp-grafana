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

    /**
     * The secondary toolbar Button, sized to match the Renderer controls. The Renderer resets the type, color and corners of the
     * buttons in it with `.root:where(.root) button` (0,1,1), which beats a Button class (0,1,0); `&&` is (0,2,0).
     */
    trigger: css({
      '&&': {
        boxSizing: 'border-box',
        height: 28,
        minHeight: 28,
        padding: '0 8px',
        gap: spacing[2],
        '& > svg': { width: 16, height: 16, flexShrink: 0 },
        borderRadius: borderRadius.md,
        color: colors.surface.foreground,
        fontFamily: 'var(--mcp-toolbar-font-family)',
        fontSize: typography.fontSize.ui.md,
        fontWeight: typography.fontWeight.medium,
        lineHeight: '26px',
        letterSpacing: 'normal',
        '@media (prefers-reduced-motion: no-preference)': {
          transition: 'var(--mcp-toolbar-transition)',
        },
        '&:hover:not(:disabled):not([aria-disabled="true"])': {
          borderColor: 'var(--mcp-secondary-border-hover)',
        },
        '&:active:not(:disabled):not([aria-disabled="true"])': {
          background: 'var(--mcp-secondary)',
        },
        '&:focus, &:focus-visible': {
          outline: '2px dotted transparent',
          outlineOffset: 2,
          boxShadow: '0 0 0 2px var(--mcp-field-focus-gap), 0 0 0 3px var(--mcp-field-focus)',
          zIndex: 1,
          transition: 'box-shadow 0.2s cubic-bezier(0.19, 1, 0.22, 1)',
        },
        '&:focus:not(:focus-visible)': { outline: 'none', boxShadow: 'none' },
      },
    }),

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
