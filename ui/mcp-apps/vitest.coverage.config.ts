import { defineConfig, mergeConfig } from 'vitest/config';
import base from './vitest.config';

// All frontend code currently belongs to @grafana/dataviz-squad.
// Explicit includes keep untested source files in the coverage denominator.
export default mergeConfig(base, defineConfig({
  test: {
    coverage: {
      provider: 'v8',
      include: ['app/**/*.{ts,tsx}', 'src/**/*.{ts,tsx}'],
      exclude: ['**/*.d.ts'],
      reporter: ['json-summary'],
    },
  },
}));
