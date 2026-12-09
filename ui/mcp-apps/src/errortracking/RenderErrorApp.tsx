import { McpAppShell, type McpAppColorMode } from '../McpAppShell';
import { ErrorCard } from './ErrorCard';
import type { ErrorViewResult } from './types';

export interface RenderErrorAppProps {
  result: ErrorViewResult;
  colorMode: McpAppColorMode;
}

export function RenderErrorApp({ result, colorMode }: RenderErrorAppProps) {
  return (
    <McpAppShell
      product="Grafana Error Tracking"
      scope={result.projectName}
      colorMode={colorMode}
      density="compact"
      summary={{ label: 'Error', title: result.exceptionType, description: result.message }}
    >
      <ErrorCard result={result} />
    </McpAppShell>
  );
}
