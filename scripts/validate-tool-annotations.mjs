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

// This repository registers tools via mcpgrafana.MustTool("name", ...), often
// with the name on the line after the call. Match any qualified MustTool call.
const DEF_RE = /\b(?:[A-Za-z_][\w.]*\.)?MustTool\s*\(\s*"([^"]+)"/g;

// Annotations are set with option helpers (WithReadOnlyHintAnnotation(false)),
// not object literals. Keep the object-literal form for older definitions.
function hint(block, helper, legacy) {
  const viaHelper = new RegExp(`\\b${helper}\\s*\\(\\s*(true|false|mcp\\.True|mcp\\.False)\\s*\\)`).exec(block);
  if (viaHelper) return /true/i.test(viaHelper[1]);
  const viaLiteral = new RegExp(`\\b${legacy}\\s*:\\s*(true|false|mcp\\.True|mcp\\.False)`).exec(block);
  return viaLiteral ? /true/i.test(viaLiteral[1]) : null;
}

// Return the balanced text of the call starting at its opening parenthesis.
// A fixed character window misattributes hints: long descriptions push the
// tool's own annotations out of range, short ones borrow the next tool's.
function definitionBlock(src, open) {
  let depth = 0;
  let quote = null;
  let lineComment = false;
  let blockComment = false;
  for (let i = open; i < src.length; i++) {
    const c = src[i];
    const n = src[i + 1];
    if (lineComment) {
      if (c === '\n') lineComment = false;
      continue;
    }
    if (blockComment) {
      if (c === '*' && n === '/') {
        blockComment = false;
        i++;
      }
      continue;
    }
    if (quote) {
      if (c === '\\') {
        i++;
      } else if (c === quote) {
        quote = null;
      }
      continue;
    }
    if (c === '/' && n === '/') {
      lineComment = true;
      i++;
      continue;
    }
    if (c === '/' && n === '*') {
      blockComment = true;
      i++;
      continue;
    }
    if (c === '"' || c === "'" || c === '`') {
      quote = c;
      continue;
    }
    if (c === '(') depth++;
    else if (c === ')') {
      depth--;
      if (depth === 0) return src.slice(open, i + 1);
    }
  }
  return src.slice(open);
}

// Only unambiguous verbs drive a semantic check. "run" and "query" are not
// classified: run_panel_query is read-only, query_datasource may be destructive.
const MUTATING = /(?:^|_)(create|update|delete|remove|write|patch|upload|send|destroy|drop)(?:_|$)/i;
const READING = /(?:^|_)(list|get|describe|inspect|read|fetch)(?:_|$)/i;

let files;
try {
  files = readdirSync(TOOLS).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'));
} catch {
  files = [];
}

const errors = [];
const duplicates = [];
const seen = new Map();
const tools = [];
for (const f of files) {
  const src = readFileSync(join(TOOLS, f), 'utf8');
  DEF_RE.lastIndex = 0;
  let m;
  while ((m = DEF_RE.exec(src)) !== null) {
    const name = m[1];
    if (!/^[a-z][a-z0-9_-]{1,63}$/.test(name)) continue;
    const open = src.indexOf('(', m.index);
    const block = definitionBlock(src, open);
    const line = src.slice(0, m.index).split('\n').length;
    const at = `${f}:${line}`;

    // Names may be registered more than once for mutually exclusive variants
    // (feature flags / config branches). Static text cannot tell those apart,
    // so report them instead of rejecting the whole manifest.
    if (seen.has(name)) duplicates.push({ name, at, first: seen.get(name) });
    else seen.set(name, at);

    const readOnly = hint(block, 'WithReadOnlyHintAnnotation', 'readOnlyHint');
    const destructive = hint(block, 'WithDestructiveHintAnnotation', 'destructiveHint');
    // An explicit false is a valid annotation: additive creates deliberately
    // set both hints to false.
    const annotated = readOnly !== null || destructive !== null;
    if (!annotated) errors.push(`${name} (${at}): missing readOnlyHint/destructiveHint annotation`);
    if (readOnly === true && MUTATING.test(name)) errors.push(`${name} (${at}): mutating name but marked readOnly`);
    if (destructive === true && READING.test(name)) errors.push(`${name} (${at}): read-like name but marked destructive`);
    tools.push({
      name,
      file: relative(REPO, join(TOOLS, f)),
      line,
      readOnly,
      destructive,
    });
  }
}

const report = {
  tools: tools.length,
  files: files.length,
  annotated: tools.filter((t) => t.readOnly !== null || t.destructive !== null).length,
  duplicates,
  errors,
};
if (process.argv.includes('--json')) console.log(JSON.stringify(report, null, 2));
else {
  console.log(
    `MCP tools: ${tools.length} definitions in ${files.length} Go files, ${report.annotated} annotated` +
      (duplicates.length ? `, ${duplicates.length} alternate registrations` : ''),
  );
  if (errors.length) {
    for (const e of errors) console.error(`  - ${e}`);
    console.error(`\n${errors.length} problem(s). Annotations drive agent confirmation prompts.`);
  } else {
    console.log('OK: annotations present and consistent with tool semantics.');
  }
}
process.exitCode = errors.length ? 1 : tools.length === 0 ? 2 : 0;
