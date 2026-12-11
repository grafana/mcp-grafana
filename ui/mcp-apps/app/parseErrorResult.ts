import type { ErrorViewResult } from '../src/errortracking/types';

const object = (value: unknown): value is Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value);
const finite = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value);
const optional = (value: unknown, type: 'string' | 'number' | 'boolean') => value === undefined || typeof value === type;

export function parseErrorResult(value: unknown): ErrorViewResult | undefined {
  if (
    !object(value) ||
    !finite(value.id) ||
    typeof value.projectName !== 'string' ||
    typeof value.exceptionType !== 'string' ||
    typeof value.message !== 'string' ||
    !finite(value.eventCount) ||
    typeof value.firstSeen !== 'string' ||
    typeof value.lastSeen !== 'string'
  ) {
    return undefined;
  }
  if (value.latestEvent !== undefined) {
    if (!object(value.latestEvent) || !Array.isArray(value.latestEvent.frames)) {
      return undefined;
    }
    for (const frame of value.latestEvent.frames) {
      if (
        !object(frame) ||
        !optional(frame.filename, 'string') ||
        !optional(frame.function, 'string') ||
        !optional(frame.lineno, 'number') ||
        !optional(frame.inApp, 'boolean')
      ) {
        return undefined;
      }
    }
  }
  return value as unknown as ErrorViewResult;
}
