import { css } from '@emotion/css';
import { getDesignTokens } from '../design';

export const getErrorCardStyles = () => {
  const {
    primitives: { borderRadius, borderWidth, spacing, typography },
    semantic: { colors },
  } = getDesignTokens();

  return {
    card: css({
      display: 'flex',
      flexDirection: 'column',
      gap: spacing[4],
      minWidth: 0,
    }),
    facts: css({
      display: 'flex',
      flexWrap: 'wrap',
      gap: spacing[4],
      margin: 0,
    }),
    fact: css({
      display: 'flex',
      flexDirection: 'column',
      gap: spacing[1],
      minWidth: 0,
    }),
    factLabel: css({
      color: colors.interactive.mutedForeground,
      fontSize: typography.fontSize.ui.xs,
    }),
    factValue: css({
      margin: 0,
      color: colors.surface.foreground,
      fontSize: typography.fontSize.ui.md,
      fontWeight: typography.fontWeight.medium,
    }),
    heading: css({
      margin: 0,
      color: colors.surface.foreground,
      fontSize: typography.fontSize.ui.md,
      fontWeight: typography.fontWeight.semibold,
    }),
    frames: css({
      display: 'flex',
      flexDirection: 'column',
      margin: 0,
      padding: 0,
      listStyle: 'none',
      border: `${borderWidth.thin} solid ${colors.line.border}`,
      borderRadius: borderRadius.md,
    }),
    frame: css({
      display: 'flex',
      justifyContent: 'space-between',
      gap: spacing[3],
      padding: `${spacing[2]} ${spacing[3]}`,
      fontFamily: typography.fontFamily.monospace,
      fontSize: typography.fontSize.monospace.sm,
      color: colors.interactive.mutedForeground,
      '& + &': {
        borderBlockStart: `${borderWidth.thin} solid ${colors.line.border}`,
      },
      '&[data-in-app="true"]': {
        color: colors.surface.foreground,
      },
    }),
    location: css({
      minWidth: 0,
      overflowWrap: 'anywhere',
    }),
    empty: css({
      margin: 0,
      color: colors.interactive.mutedForeground,
    }),
  };
};
