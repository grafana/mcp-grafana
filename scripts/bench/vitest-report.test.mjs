import { test } from 'node:test';
import assert from 'node:assert/strict';
import { convert } from './vitest-report.mjs';

test('preserves passed, failed and skipped assertions and durations', () => {
  const result = convert({ success: false, startTime: 1000, testResults: [{
    name: '/test.ts', startTime: 1000, endTime: 1100, status: 'failed',
    assertionResults: ['passed', 'failed', 'pending'].map(status => ({ status, fullName: status, duration: 5, failureMessages: ['failure'] })),
  }] });
  assert.deepEqual(result.stats, { startTime: new Date(1000).toISOString(), duration: 100, expected: 1, unexpected: 1, skipped: 1, flaky: 0 });
  assert.equal(result.suites[0].specs[1].tests[0].results[0].error.message, 'failure');
});
test('reports module failures and unhandled run errors', () => {
  for (const testResults of [[], [{ name: '/broken.ts', status: 'failed', assertionResults: [], message: 'setup failed' }]]) {
    assert.equal(convert({ success: false, startTime: 1000, testResults }).stats.unexpected, 1);
  }
});
test('rejects malformed input', () => assert.throws(() => convert({})));
