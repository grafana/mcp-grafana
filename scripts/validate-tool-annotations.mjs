#!/usr/bin/env node
/**
 * Validate MCP tool annotations against tool semantics.
 *
 * Root cause: tools/ registers MCP tools whose annotations (readOnlyHint,
 * destructiveHint) are what a client/agent uses to decide whether a call needs
 * confirmation. A mutating tool marked read-only - or a mutating tool with no
 * annotation at all - is both a safety issue and a source of wrong agent
 * behaviour. The Go compiler cannot catch a semantic mismatch, and the
 * existing scripts/check-commit-override.sh only checks commit metadata.
 *
 * Parses Go source text (no Go toolchain or dependency needed).
 *
 *   node scripts/validate-tool-annotations.mjs
 *   node scripts/validate-tool-annotations.mjs --json
 */
import { readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

const REPO = join(fileURLToPath(new URL('.', import.meta.url)), '..');
const TOOLS = join(REPO, 'tools');
// mcp.NewTool("name", ...) / Name: "name"
const DEF_RE = /(?:mcp\.NewTool|NewTool)\s*\(\s*"([^"]+)"|\bName\s*:\s*"([^"]+)"/g;
const READONLY = /readOnlyHint\s*:\s*(?:true|mcp\.True|true)/;
const DESTRUCTIVE = /destructiveHint\s*:\s*(?:true|mcp\.True|true)/;
const MUTATING = /(?:^|_)(create|update|delete|remove|write|set|add|patch|restore|enable|disable|execute|run|apply|upload|send)(?:_|$)/i;
const READING = /(?:^|_)(list|get|query|search|read|find|fetch|describe|inspect|check)(?:_|$)/i;

let files;
try { files = readdirSync(TOOLS).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go')); }
catch { files = []; }

const errors = [];
const seen = new Map();
const tools = [];
for (const f of files) {
  const src = readFileSync(join(TOOLS, f), 'utf8');
  DEF_RE.lastIndex = 0;
  let m;
  while ((m = DEF_RE.exec(src)) !== null) {
    const name = m[1] ?? m[2];
    if (!/^[a-z][a-z0-9_-]{1,63}$/.test(name)) continue;
    const window = src.slice(m.index, m.index + 1600);
    const line = src.slice(0, m.index).split('\n').length;
    const at = `${f}:${line}`;
    if (seen.has(name)) errors.push(`duplicate tool name "${name}" at ${at} and ${seen.get(name)}`);
    seen.set(name, at);
    const readOnly = READONLY.test(window);
    const destructive = DESTRUCTIVE.test(window);
    const annotated = readOnly || destructive;
    if (!annotated) errors.push(`${name} (${at}): missing readOnlyHint/destructiveHint annotation`);
    if (readOnly && MUTATING.test(name)) errors.push(`${name} (${at}): mutating name but marked readOnly`);
    if (destructive && READING.test(name)) errors.push(`${name} (${at}): read-like name but marked destructive`);
    tools.push({ name, file: relative(REPO, join(TOOLS, f)), line, readOnly, destructive });
  }
}

const report = { tools: tools.length, files: files.length, annotated: tools.filter((t) => t.readOnly || t.destructive).length, errors };
if (process.argv.includes('--json')) console.log(JSON.stringify(report, null, 2));
else {
  console.log(`MCP tools: ${tools.length} definitions in ${files.length} Go files, ${report.annotated} annotated`);
  if (errors.length) { for (const e of errors) console.error(`  - ${e}`); console.error(`\n${errors.length} problem(s). Annotations drive agent confirmation prompts.`); }
  else console.log('OK: names unique, annotations present and consistent with tool semantics.');
}
process.exitCode = errors.length ? 1 : tools.length === 0 ? 2 : 0;
