// Adapt Vitest's JSON reporter to the Playwright schema accepted by Grafana Bench.
import { readFileSync, writeFileSync } from 'node:fs';
import { relative } from 'node:path';

export function convert(report) {
  if (!Array.isArray(report.testResults) || !Number.isFinite(report.startTime)) {
    throw new Error('Invalid Vitest JSON report');
  }
  const stats = { startTime: new Date(report.startTime).toISOString(), duration: 0, expected: 0, unexpected: 0, skipped: 0, flaky: 0 };
  const suites = report.testResults.map(file => {
    const specs = file.assertionResults.map(test => {
      const status = test.status === 'passed' ? 'expected' : test.status === 'failed' ? 'unexpected' : 'skipped';
      stats[status]++;
      return {
        title: test.fullName, file: relative(process.cwd(), file.name),
        tests: [{ status, projectId: 'vitest', results: [{
          status: test.status, duration: test.duration ?? 0,
          startTime: new Date(file.startTime ?? report.startTime).toISOString(),
          error: { message: (test.failureMessages ?? []).join('\n') },
        }] }],
      };
    });
    // Module/setup failures can have no failed assertion. Preserve them in Bench.
    if (file.status === 'failed' && !specs.some(spec => spec.tests[0].status === 'unexpected')) {
      stats.unexpected++;
      specs.push({ title: 'Test module failure', file: file.name, tests: [{ status: 'unexpected', results: [{ duration: 0, error: { message: file.message || 'Test module failed' } }] }] });
    }
    stats.duration = Math.max(stats.duration, (file.endTime ?? report.startTime) - report.startTime);
    return { title: file.name, specs };
  });
  if (!report.success && stats.unexpected === 0) {
    stats.unexpected++;
    suites.push({ title: 'Vitest', specs: [{ title: 'Unhandled test run error', file: '', tests: [{ status: 'unexpected', results: [{ duration: 0, error: { message: 'Vitest reported an unsuccessful run' } }] }] }] });
  }
  return { config: { projects: [{ id: 'vitest', testDir: 'ui/mcp-apps/test' }] }, suites, stats };
}

if (process.argv[1] && import.meta.url === new URL(process.argv[1], 'file:').href) {
  writeFileSync(process.argv[3], JSON.stringify(convert(JSON.parse(readFileSync(process.argv[2], 'utf8')))));
}
