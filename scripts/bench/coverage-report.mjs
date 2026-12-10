import { readFileSync, writeFileSync } from 'node:fs';

// Istanbul json-summary uses "total"; Bench jscoverage expects "summary".
const coverage = JSON.parse(readFileSync(process.argv[2], 'utf8'));
for (const metric of ['lines', 'statements', 'functions', 'branches']) {
  const value = coverage.total?.[metric]?.pct;
  if (!Number.isFinite(value) || value < 0 || value > 100) {
    throw new Error(`Invalid or missing ${metric} coverage percentage`);
  }
}
writeFileSync(process.argv[3], JSON.stringify({
  team: '@grafana/dataviz-squad',
  commit: process.env.GITHUB_SHA || 'local',
  timestamp: new Date().toISOString(),
  summary: coverage.total,
}, null, 2));
