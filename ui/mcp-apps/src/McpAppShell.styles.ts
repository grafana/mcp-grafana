import { css } from '@emotion/css';
import { type CSSVariablesByColorMode, getDesignTokens } from './design';

export const FEEDBACK_TONES = ['success', 'warning', 'error', 'info'] as const;

/** The background, border and icon color of each alert severity, as CSS variables. */
const alertVariables = (tones: Record<string, [string, string, string]>) =>
  Object.fromEntries(
    Object.entries(tones).flatMap(([tone, [background, border, text]]) => [
      [`mcp-alert-${tone}-background`, background],
      [`mcp-alert-${tone}-border`, border],
      [`mcp-alert-${tone}-text`, text],
    ]),
  );

export const mcpAppShellCSSVariables: CSSVariablesByColorMode = (() => {
  const {
    primitives: { colors },
  } = getDesignTokens();

  return {
    light: {
      'mcp-app-shell-summary-label': colors.brandOrange[700],
      // Quiet app-content surface; candidate for a semantic design token.
      'mcp-app-shell-content-surface': colors.neutral[50],
      // Alerts: the subtle background and border of each severity, and its text color.
      ...alertVariables({
        success: ['#ebf5ef', '#c7e1d2', '#2e7b57'],
        warning: ['#fff5e7', '#f4daae', '#6a4f0e'],
        error: ['#fff0f2', '#fad7d8', '#bb2a3b'],
        info: ['#ebf5ff', '#d6e4fa', '#315185'],
      }),
      'mcp-alert-action-background': '#121111',
      'mcp-alert-action-text': '#ffffff',
    },
    dark: {
      'mcp-app-shell-summary-label': colors.brandOrange[400],
      // Quiet app-content surface; candidate for a semantic design token.
      'mcp-app-shell-content-surface': colors.smoke[900],
      ...alertVariables({
        success: ['#0d2016', '#173426', '#59a880'],
        warning: ['#1f1600', '#362805', '#c08e2e'],
        error: ['#2c0b10', '#46191f', '#ea5f69'],
        info: ['#0d1727', '#192a43', '#6e98db'],
      }),
      'mcp-alert-action-background': '#dadee3',
      'mcp-alert-action-text': '#090b0f',
    },
  };
})();

const buildMcpAppShellStyles = () => {
  const {
    primitives: { borderRadius, borderWidth, spacing, typography },
    semantic: { colors },
  } = getDesignTokens();

  return {
    shellContainer: css({
      width: '100%',
      maxWidth: '720px',
      minWidth: 0,
      containerType: 'inline-size',
    }),
    wideContainer: css({ maxWidth: '1280px' }),
    shell: css({
      boxSizing: 'border-box',
      display: 'flex',
      flexDirection: 'column',
      gap: spacing[3],
      width: '100%',
      maxWidth: '720px', // The MCP Apps shell has a fixed reference measure, not a design-token role.
      minWidth: 0,
      padding: spacing[5],
      border: `${borderWidth.thin} solid ${colors.line.border}`,
      borderRadius: '16px', // No radius token resolves to the Figma frame's exact 16px radius (xl is 14px; 2xl is 18px).
      backgroundColor: colors.surface.background,
      color: colors.surface.foreground,
      fontFamily: typography.fontFamily.ui,
      fontSize: typography.fontSize.ui.sm,
      lineHeight: '18px', // The 12/18 MCP Apps body role is not yet represented by a line-height token.
      containerType: 'inline-size',
    }),
    wide: css({ maxWidth: '1280px' }), // Dense visualizations need room for an adjacent inspector.
    compact: css({
      padding: spacing[4],
      '@container (max-width: 480px)': { padding: spacing[3] },
    }),
    compactSummary: css({ padding: spacing[3] }),
    header: css({
      display: 'flex',
      alignItems: 'flex-start',
      justifyContent: 'space-between',
      gap: spacing[3],
      minWidth: 0,
      flexWrap: 'wrap',
    }),
    identity: css({
      display: 'flex',
      alignItems: 'center',
      gap: spacing[2],
      minWidth: 0,
      flex: '1 1 240px',
    }),
    logo: css({
      display: 'block',
      width: spacing[4],
      height: spacing[4],
      flex: '0 0 auto',
    }),
    identityText: css({
      display: 'flex',
      alignItems: 'baseline',
      gap: spacing[1],
      minWidth: 0,
      flexWrap: 'wrap',
      overflowWrap: 'anywhere',
    }),
    product: css({
      color: colors.surface.foreground,
      fontWeight: typography.fontWeight.semibold,
    }),
    separator: css({
      color: colors.interactive.mutedForegroundSubtle,
    }),
    scope: css({
      minWidth: 0,
      color: colors.interactive.mutedForeground,
      overflowWrap: 'anywhere',
    }),
    headerActions: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'flex-end',
      gap: spacing[1],
      minWidth: 0,
      flex: '0 1 auto',
      flexWrap: 'wrap',
    }),
    summary: css({
      display: 'flex',
      flexDirection: 'column',
      gap: spacing[1],
      minWidth: 0,
      padding: `${spacing[4]} ${spacing[5]}`,
      borderRadius: borderRadius.md,
      backgroundColor: 'var(--mcp-app-shell-content-surface)',
      color: colors.surface.cardForeground,
    }),
    summaryHeader: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'space-between',
      flexWrap: 'wrap',
      gap: spacing[2],
    }),
    summaryLabel: css({
      color: 'var(--mcp-app-shell-summary-label)',
      fontSize: typography.fontSize.ui.sm,
      fontWeight: typography.fontWeight.medium,
      overflowWrap: 'anywhere',
    }),
    summaryTitle: css({
      margin: 0,
      color: colors.surface.cardForeground,
      fontSize: typography.fontSize.ui.sm,
      fontWeight: typography.fontWeight.normal,
      lineHeight: '18px', // The compact heading role does not yet expose a line-height token.
      overflowWrap: 'anywhere',
    }),
    summaryDescription: css({
      margin: 0,
      color: colors.interactive.mutedForeground,
      overflowWrap: 'anywhere',
    }),
    content: css({
      display: 'flex',
      flexDirection: 'column',
      gap: spacing[3],
      minWidth: 0,
    }),
    footer: css({
      display: 'flex',
      flexDirection: 'column',
      gap: spacing[3],
      minWidth: 0,
    }),
    // An alert: icon, message, action and Close in one row, on the subtle colors of its severity.
    // The icon and the message start at the top, so a message of two lines keeps the icon on its first line; the
    // action and Close center on the row. Below 480px the action goes under the message and Close stays top right.
    feedback: css({
      display: 'grid',
      gridTemplateColumns: 'auto minmax(0, 1fr) auto auto',
      gridTemplateAreas: '"icon message action close"',
      alignItems: 'center',
      columnGap: spacing[2],
      rowGap: spacing[2],
      minWidth: 0,
      padding: spacing[2],
      border: `${borderWidth.thin} solid var(--alert-border)`,
      borderRadius: borderRadius.md,
      backgroundColor: 'var(--alert-background)',
      color: colors.surface.foreground,
      '@container (max-width: 480px)': {
        gridTemplateColumns: 'auto minmax(0, 1fr) auto',
        gridTemplateAreas: '"icon message close" ". action ."',
        alignItems: 'start',
      },
    }),
    // Without an action, no empty track keeps a gap beside Close or a row under the message.
    feedbackNoAction: css({
      gridTemplateColumns: 'auto minmax(0, 1fr) auto',
      gridTemplateAreas: '"icon message close"',
      '@container (max-width: 480px)': {
        gridTemplateAreas: '"icon message close"',
      },
    }),
    // The colors of each severity, for the variables that feedback reads.
    feedbackTone: Object.fromEntries(
      FEEDBACK_TONES.map((tone) => [
        tone,
        css({
          '--alert-background': `var(--mcp-alert-${tone}-background)`,
          '--alert-border': `var(--mcp-alert-${tone}-border)`,
          '--alert-text': `var(--mcp-alert-${tone}-text)`,
        }),
      ]),
    ) as Record<(typeof FEEDBACK_TONES)[number], string>,
    // The icon and the first 18px line of the message sit 3px down, centered in the 24px row of the action: level
    // with it on one line, and on the first line of a longer message.
    feedbackIcon: css({
      gridArea: 'icon',
      alignSelf: 'start',
      display: 'inline-flex',
      alignItems: 'center',
      height: '18px',
      marginTop: '3px',
      color: 'var(--alert-text)',
    }),
    feedbackMessage: css({
      gridArea: 'message',
      alignSelf: 'start',
      minWidth: 0,
      paddingBlock: '3px',
      overflowWrap: 'anywhere',
    }),
    tipMessage: css({ minWidth: 0, flex: '1 1 auto', overflowWrap: 'anywhere' }),
    feedbackAction: css({ gridArea: 'action', display: 'flex', justifySelf: 'start' }),
    feedbackPrimary: css({
      minHeight: 24,
      fontSize: typography.fontSize.ui.sm,
      background: 'var(--mcp-alert-action-background)',
      color: 'var(--mcp-alert-action-text)',
      '&:hover:not(:disabled):not([aria-disabled="true"])': {
        background: 'color-mix(in oklab, var(--mcp-alert-action-background) 85%, transparent)',
      },
    }),
    feedbackClose: css({ gridArea: 'close', padding: 4, color: colors.surface.foreground }),
    // The action of a tip, which keeps the row of a flex layout.
    tipAction: css({ flex: '0 0 auto', display: 'flex', alignItems: 'center', height: '18px' }),
    tipIcon: css({ display: 'inline-flex', alignItems: 'center', height: '18px', flex: '0 0 auto' }),
    tip: css({
      display: 'flex',
      alignItems: 'flex-start',
      gap: spacing[2],
      minWidth: 0,
      padding: `${spacing[2]} ${spacing[3]}`,
      borderRadius: borderRadius.md,
      backgroundColor: colors.interactive.muted,
      color: colors.interactive.mutedForeground,
    }),
    actions: css({
      display: 'flex',
      justifyContent: 'flex-start',
      alignItems: 'center',
      gap: spacing[2],
      minWidth: 0,
      flexWrap: 'wrap',
    }),
    loadingIndicator: css({
      display: 'inline-flex',
      alignItems: 'center',
      justifyContent: 'center',
      width: spacing[4],
      height: spacing[4],
      flex: '0 0 auto',
    }),
    narrowHeaderActions: css({
      '@container (max-width: 360px)': {
        width: '100%',
        justifyContent: 'flex-start',
      },
    }),
    narrowFeedback: css({
      '@container (max-width: 360px)': {
        flexWrap: 'wrap',
      },
    }),
    narrowFeedbackAction: css({
      '@container (max-width: 360px)': {
        width: '100%',
      },
    }),
    narrowActions: css({
      '@container (max-width: 360px)': {
        justifyContent: 'stretch',
        flexDirection: 'column',
        alignItems: 'stretch',
      },
    }),
  };
};

// The tokens are static, so the classes are the same for every render: build them once.
let shellStyles: ReturnType<typeof buildMcpAppShellStyles> | undefined;
export const getMcpAppShellStyles = () => (shellStyles ??= buildMcpAppShellStyles());
