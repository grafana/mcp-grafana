import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join, resolve } from 'node:path';

const FIRST_PARTY_PACKAGES = new Set(['@grafana/mcp-shell', '@grafana/mcp-panel-viewer']);
const LICENSE_FILE = /^(LICEN[CS]E|COPYING)([._-].+)?$/i;
const NOTICE_FILE = /^NOTICE(\..+)?$/i;
const README_FILE = /^README(\..+)?$/i;
const ATX_LICENSE_HEADING = /^(#{1,6})\s+(?:licen[cs]e|licensing|copyright)\b.*$/i;
const SETEXT_LICENSE_HEADING = /^(?:licen[cs]e|licensing|copyright)\s*$/i;
const LICENSE_BODY_SIGNAL = /copyright|permission|redistribut|licensed under|public domain|waived|warranty|apache license|mozilla public/i;

const normalize = (text) => text.replace(/\r\n?/g, '\n').trim();
const normalizeForDedup = (text) => text.replace(/\s+/g, ' ').trim();

/** Escapes sequences that would close a JS block comment or an inline HTML `<script>` element. */
const safeCommentBody = (text) => text.replace(/\*\//g, '* /').replace(/<\/(script)/gi, '<\\/$1');

/** Finds the nearest package directory under `node_modules` for a bundled module id. */
function findNodeModulesPackageDir(moduleId) {
  const clean = moduleId.replace(/^\0/, '').split('?')[0].replace(/\\/g, '/');
  const idx = clean.lastIndexOf('/node_modules/');
  if (idx < 0) return undefined;
  const after = clean.slice(idx + '/node_modules/'.length);
  const parts = after.split('/');
  const pkgName = parts[0]?.startsWith('@') ? `${parts[0]}/${parts[1] ?? ''}` : parts[0];
  if (!pkgName || pkgName.startsWith('.')) return undefined;
  const candidate = `${clean.slice(0, idx)}/node_modules/${pkgName}`;
  return existsSync(join(candidate, 'package.json')) ? candidate : undefined;
}

const cmp = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

function readMatchingFiles(dir, pattern) {
  if (!existsSync(dir)) return [];
  return readdirSync(dir, { withFileTypes: true })
    .filter((entry) => entry.isFile() && pattern.test(entry.name))
    .map((entry) => entry.name)
    .sort(cmp)
    .map((name) => normalize(readFileSync(join(dir, name), 'utf8')))
    .filter(Boolean);
}

/** Extracts a verbatim License/Copyright section from a package's README when no standalone LICENSE file is shipped. */
function extractReadmeLicense(pkgDir) {
  const readmes = readMatchingFiles(pkgDir, README_FILE);
  for (const readme of readmes) {
    const lines = readme.split('\n');
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const atx = ATX_LICENSE_HEADING.exec(line);
      let start = -1;
      let headingLevel = 0;
      if (atx) {
        headingLevel = atx[1].length;
        start = i + 1;
      } else if (SETEXT_LICENSE_HEADING.test(line) && i + 1 < lines.length && /^[-=]{2,}\s*$/.test(lines[i + 1])) {
        headingLevel = lines[i + 1].trim().startsWith('=') ? 1 : 2;
        start = i + 2;
      }
      if (start < 0) continue;

      let end = lines.length;
      for (let j = start; j < lines.length; j++) {
        const nextAtx = /^(#{1,6})\s+/.exec(lines[j]);
        if (nextAtx && nextAtx[1].length <= headingLevel) {
          end = j;
          break;
        }
        if (j + 1 < lines.length && lines[j].trim() && /^[-=]{2,}\s*$/.test(lines[j + 1])) {
          const nextLevel = lines[j + 1].trim().startsWith('=') ? 1 : 2;
          if (nextLevel <= headingLevel) {
            end = j;
            break;
          }
        }
      }

      const section = lines
        .slice(start, end)
        .join('\n')
        .replace(/&lt;/g, '<')
        .replace(/&gt;/g, '>')
        .trim();
      if (section && LICENSE_BODY_SIGNAL.test(section)) {
        return section;
      }
    }
  }
  return '';
}

function collectPackageEntry(pkgDir) {
  const pkgJsonPath = join(pkgDir, 'package.json');
  if (!existsSync(pkgJsonPath)) return undefined;
  const pkg = JSON.parse(readFileSync(pkgJsonPath, 'utf8'));
  if (!pkg.name || FIRST_PARTY_PACKAGES.has(pkg.name)) return undefined;
  const label = pkg.version ? `${pkg.name}@${pkg.version}` : String(pkg.name);
  const licenseId = typeof pkg.license === 'string' ? pkg.license : typeof pkg.license?.type === 'string' ? pkg.license.type : 'UNKNOWN';
  const licenses = readMatchingFiles(pkgDir, LICENSE_FILE);
  const notices = readMatchingFiles(pkgDir, NOTICE_FILE);
  const licenseText = licenses.join('\n\n') || extractReadmeLicense(pkgDir);
  if (!licenseText) {
    throw new Error(`Missing license/notice text for bundled package ${label} (${licenseId}) in ${pkgDir}`);
  }
  return {
    key: `${pkg.name}@${pkg.version ?? ''}`,
    label,
    licenseId,
    licenseText,
    noticeText: notices.join('\n\n'),
  };
}

function resolvePackageEntry(req, pkgName) {
  try {
    const pkgJsonPath = req.resolve(`${pkgName}/package.json`);
    return { pkgJsonPath, entry: collectPackageEntry(dirname(pkgJsonPath)) };
  } catch (err) {
    if (err?.code === 'MODULE_NOT_FOUND' || err?.code === 'ERR_PACKAGE_PATH_NOT_EXPORTED') {
      return undefined;
    }
    throw err;
  }
}

/**
 * Resolves packages pre-bundled inside `ui/mcp-apps/renderer/renderer.js` (the Renderer itself, extracted legal
 * comments, ECharts/ZRender, and non-peer dependencies bundled into `renderer.js` such as `react-calendar` and
 * `@react-aria/{dialog,focus}`).
 */
function collectPrebundledRendererEntries(rendererDir) {
  const entries = [];
  const extras = [];

  const rendererPkg = collectPackageEntry(rendererDir);
  if (rendererPkg) entries.push(rendererPkg);

  const extractedPath = join(rendererDir, 'renderer.js.LICENSE.txt');
  if (existsSync(extractedPath)) {
    const text = normalize(readFileSync(extractedPath, 'utf8'));
    if (text) extras.push(text);
  }

  const appPkgJson = join(rendererDir, '..', 'package.json');
  if (existsSync(appPkgJson)) {
    const appReq = createRequire(appPkgJson);
    const echarts = resolvePackageEntry(appReq, 'echarts');
    if (echarts?.entry) {
      entries.push(echarts.entry);
      const zrender = resolvePackageEntry(createRequire(echarts.pkgJsonPath), 'zrender');
      if (zrender?.entry) entries.push(zrender.entry);
    }

    // Packages pre-bundled into renderer.js that are also direct dependencies of @grafana/ui in this workspace.
    const grafanaUi = resolvePackageEntry(appReq, '@grafana/ui');
    if (grafanaUi) {
      const uiReq = createRequire(grafanaUi.pkgJsonPath);
      for (const pkgName of ['react-calendar', '@react-aria/dialog', '@react-aria/focus']) {
        const resolved = resolvePackageEntry(uiReq, pkgName);
        if (resolved?.entry) {
          entries.push(resolved.entry);
          if (pkgName === 'react-calendar') {
            const rcReq = createRequire(resolved.pkgJsonPath);
            for (const subPkg of ['@wojtekmaj/date-utils', 'get-user-locale', 'warning']) {
              const sub = resolvePackageEntry(rcReq, subPkg);
              if (sub?.entry) entries.push(sub.entry);
            }
          }
        }
      }
    }
  }

  return { entries, extras };
}

/** Formats a deduplicated `/*! ... * /` legal banner for all third-party modules bundled into `moduleIds`. */
export function buildLicenseBanner(moduleIds, options = {}) {
  const byKey = new Map();
  const extraBlocks = [];
  const rendererDir = options.rendererDir ? resolve(options.rendererDir).replace(/\\/g, '/') : undefined;
  let sawRenderer = false;

  for (const id of moduleIds) {
    const clean = id.replace(/^\0/, '').split('?')[0].replace(/\\/g, '/');
    if (rendererDir && clean.startsWith(`${rendererDir}/`)) {
      sawRenderer = true;
    }
    const pkgDir = findNodeModulesPackageDir(id);
    if (!pkgDir) continue;
    const entry = collectPackageEntry(pkgDir);
    if (entry && !byKey.has(entry.key)) {
      byKey.set(entry.key, entry);
    }
  }

  if (Array.isArray(options.extraPackages) && options.resolveFrom) {
    const req = createRequire(resolve(options.resolveFrom));
    for (const pkgName of options.extraPackages) {
      const pkgDir = dirname(req.resolve(`${pkgName}/package.json`));
      const entry = collectPackageEntry(pkgDir);
      if (entry && !byKey.has(entry.key)) byKey.set(entry.key, entry);
    }
  }

  if (sawRenderer && rendererDir) {
    const { entries, extras } = collectPrebundledRendererEntries(rendererDir);
    for (const entry of entries) {
      if (!byKey.has(entry.key)) byKey.set(entry.key, entry);
    }
    extraBlocks.push(...extras);
  }

  if (byKey.size === 0 && extraBlocks.length === 0) return '';

  const sorted = [...byKey.values()].sort((a, b) => cmp(a.label, b.label));
  // Group packages with identical license text (ignoring whitespace-only formatting differences) so every unique
  // license and copyright notice appears verbatim once.
  const groups = new Map();
  for (const entry of sorted) {
    const groupKey = `${entry.licenseId}\0${normalizeForDedup(entry.licenseText)}`;
    let group = groups.get(groupKey);
    if (!group) {
      group = { licenseId: entry.licenseId, licenseText: entry.licenseText, labels: [], notices: [] };
      groups.set(groupKey, group);
    }
    group.labels.push(entry.label);
    if (entry.noticeText) {
      group.notices.push(`${entry.label} NOTICE:\n${entry.noticeText}`);
    }
  }

  const sections = [];
  for (const group of groups.values()) {
    const parts = [
      `Packages (${group.licenseId}): ${group.labels.join(', ')}`,
      ...group.notices,
      group.licenseText,
    ];
    sections.push(parts.join('\n\n'));
  }
  for (const extra of extraBlocks) {
    sections.push(extra);
  }

  const body = safeCommentBody(sections.join('\n\n------------------------------------------------------------------------\n\n'));
  return `/*!\n * Third-party license notices\n *\n${body
    .split('\n')
    .map((line) => (line ? ` * ${line}` : ' *'))
    .join('\n')}\n */\n`;
}

/**
 * Vite plugin that appends verbatim third-party license notices for every bundled dependency into each emitted entry
 * chunk before single-file HTML inlining or Renderer hashing runs (#1616). Appending preserves classic-script prefixes
 * such as `var __grafanaVizRenderer=`.
 */
export function bundleLicenseNotices(options = {}) {
  return {
    name: 'grafana-bundle-license-notices',
    generateBundle(_outputOptions, bundle) {
      for (const file of Object.values(bundle)) {
        if (file.type !== 'chunk' || !file.isEntry) continue;
        const banner = buildLicenseBanner(file.moduleIds, options);
        if (banner) {
          file.code = `${file.code.endsWith('\n') ? file.code : `${file.code}\n`}${banner}`;
        }
      }
    },
  };
}
