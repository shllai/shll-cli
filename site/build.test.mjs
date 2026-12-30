/**
 * build.test.mjs — hermetic unit and integration tests for the shll.ai GitHub
 * Pages generator (site/lib.mjs + site/build.mjs). Zero network: mock GitHub
 * Releases API and mock hexokit.com servers run in-process on 127.0.0.1.
 */
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { mkdtemp, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import http from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import vm from 'node:vm';
import {
  DEFAULT_REDIRECT_RULES,
  LINEAR_OAUTH_CALLBACK_CSP,
  LINEAR_OAUTH_CALLBACK_PATH,
  applyRules,
  buildFallbackMap,
  buildVersionsManifest,
  canonicalPath,
  isFileLike,
  isLocallyOwned,
  isValidManifestVersion,
  isValidSemver,
  isValidTmuxVersion,
  mergeFloorPaths,
  render404,
  renderLinearOAuthCallback,
  renderSecurityTxt,
  renderStub,
  stripVersionPrefix,
  uniqueReposFromPolicy,
  validateAgentCopy,
  validateLocalScript,
  validateMap,
  validatePolicy,
} from './lib.mjs';

const SITE_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(SITE_DIR, '..');
const BUILD = path.join(SITE_DIR, 'build.mjs');
const REPO_POLICY_PATH = path.join(REPO_ROOT, 'versions-policy.json');
const REPO_INSTALL_PATH = path.join(REPO_ROOT, 'scripts', 'install.sh');
const REPO_LINK_PATH = path.join(REPO_ROOT, 'scripts', 'link.sh');
const REPO_FLOOR_PATH = path.join(SITE_DIR, 'fixtures', 'shll-ai-paths.txt');

const REPO_POLICY = JSON.parse(await readFile(REPO_POLICY_PATH, 'utf8'));

const SAMPLE_MAP = {
  schema: 1,
  generated_at: '2026-12-17T00:00:00.000Z',
  from: 'https://shll.ai',
  to: 'https://hexokit.com',
  keep: ['/install', '/versions.json'],
  redirects: {
    '/': 'https://hexokit.com/',
    '/getting-started/install/': 'https://hexokit.com/toolkit/install/',
    '/llms-full.txt': 'https://hexokit.com/llms-full.txt',
    '/llms.txt': 'https://hexokit.com/llms.txt',
    '/run-kit/': 'https://hexokit.com/docs/',
    '/run-kit/gui/': 'https://hexokit.com/docs/gui/',
    '/tools/wt/readme/': 'https://hexokit.com/wt/readme/',
    '/wt/': 'https://hexokit.com/wt/',
  },
  rules: DEFAULT_REDIRECT_RULES,
};

const SAMPLE_RELEASES = {
  hexokit: 'v4.0.1',
  grid: 'v0.1.0',
  'fab-kit': 'v2.34.0',
  'shll-cli': 'v0.3.12',
  tu: 'v1.4.2',
  wt: 'v0.9.0',
  idea: 'v0.5.1',
  hop: 'v0.8.3',
  gig: 'v0.4.0',
  tmux: 'v3.8a-hk3',
  gmux: 'v0.1.4',
};

function mapWith(patch) {
  return { ...structuredClone(SAMPLE_MAP), ...patch };
}

test('validatePolicy accepts repo versions-policy.json and rejects malformed entries', () => {
  const policy = validatePolicy(REPO_POLICY);
  assert.equal(Object.keys(policy).length, 12);
  assert.deepEqual(policy['run-kit'], { notify: 'minor', envelope: 'hexokit', formula: 'hexokit' });
  assert.deepEqual(policy.shll, { notify: 'patch', envelope: 'shll-cli', formula: 'shll' });
  assert.deepEqual(policy.grid, { notify: 'minor' });
  assert.deepEqual(policy.tmux, { notify: 'minor' });
  assert.deepEqual(policy.gmux, { notify: 'minor' });
  assert.equal(policy.hexomux, undefined);

  assert.throws(() => validatePolicy({}), /non-empty/);
  assert.throws(() => validatePolicy([]), /non-empty/);
  assert.throws(() => validatePolicy({ shll: { notify: 'major' } }), /notify/);
  assert.throws(() => validatePolicy({ shll: { notify: 'patch', extra: true } }), /unknown key/);
  assert.throws(() => validatePolicy({ shll: { notify: 'patch', formula: '' } }), /formula/);
  assert.throws(() => validatePolicy({ shll: { notify: 'patch', envelope: '../bad' } }), /envelope/);
});

test('uniqueReposFromPolicy deduplicates run-kit and hexokit to 11 unique repos', () => {
  const repos = uniqueReposFromPolicy(validatePolicy(REPO_POLICY));
  assert.equal(repos.length, 11);
  assert.ok(repos.includes('hexokit'));
  assert.ok(repos.includes('grid'));
  assert.ok(repos.includes('shll-cli'));
  assert.ok(repos.includes('tmux'));
  assert.ok(repos.includes('gmux'));
  assert.ok(!repos.includes('hexomux'));
  assert.ok(!repos.includes('run-kit'));
  assert.ok(!repos.includes('shll'));
});

test('stripVersionPrefix, isValidSemver, and isValidTmuxVersion handle tags and malformed strings', () => {
  assert.equal(stripVersionPrefix('v4.0.1'), '4.0.1');
  assert.equal(stripVersionPrefix('4.0.1'), '4.0.1');
  assert.equal(stripVersionPrefix('v3.8a-hk4'), '3.8a-hk4');
  assert.equal(isValidSemver('4.0.1'), true);
  assert.equal(isValidSemver('1.2.3-rc.1+build.4'), true);
  assert.equal(isValidSemver('v4.0.1'), false);
  assert.equal(isValidSemver('nightly'), false);
  assert.equal(isValidSemver('1.2'), false);
  assert.equal(isValidTmuxVersion('3.8a-hk3'), true);
  assert.equal(isValidTmuxVersion('3.8a-hk4'), true);
  assert.equal(isValidTmuxVersion('3.8a'), true);
  assert.equal(isValidTmuxVersion('nightly'), false);
  assert.equal(isValidManifestVersion('3.8a-hk3', 'tmux'), true);
  assert.equal(isValidManifestVersion('3.8a-hk3', 'hexokit'), false);
});

test('buildVersionsManifest emits schema 1 JSON and fails closed on missing or invalid versions', () => {
  const policy = validatePolicy(REPO_POLICY);
  const now = new Date('2026-12-17T05:06:07.890Z');
  const manifest = buildVersionsManifest(policy, SAMPLE_RELEASES, now);

  assert.equal(manifest.schema, 1);
  assert.equal(manifest.generated_at, '2026-12-17T05:06:07Z');
  assert.equal(Object.keys(manifest.tools).length, 12);
  assert.deepEqual(manifest.tools.hexokit, { latest: '4.0.1', notify: 'minor', formula: 'hexokit' });
  assert.deepEqual(manifest.tools['run-kit'], { latest: '4.0.1', notify: 'minor', formula: 'hexokit' });
  assert.deepEqual(manifest.tools.grid, { latest: '0.1.0', notify: 'minor', formula: 'grid' });
  assert.deepEqual(manifest.tools.shll, { latest: '0.3.12', notify: 'patch', formula: 'shll' });
  assert.deepEqual(manifest.tools.tmux, { latest: '3.8a-hk3', notify: 'minor', formula: 'tmux' });
  assert.deepEqual(manifest.tools.gmux, { latest: '0.1.4', notify: 'minor', formula: 'gmux' });

  const missingGig = { ...SAMPLE_RELEASES };
  delete missingGig.gig;
  assert.throws(() => buildVersionsManifest(policy, missingGig, now), /missing latest release version.*gig/);
  assert.throws(
    () => buildVersionsManifest(policy, { ...SAMPLE_RELEASES, hexokit: 'nightly' }, now),
    /invalid semver.*hexokit/,
  );
  assert.throws(
    () => buildVersionsManifest(policy, { ...SAMPLE_RELEASES, tmux: 'nightly' }, now),
    /invalid semver.*tmux/,
  );
});

test('validateLocalScript accepts repo install.sh and link.sh and rejects broken scripts', async () => {
  const installText = await readFile(REPO_INSTALL_PATH, 'utf8');
  const linkText = await readFile(REPO_LINK_PATH, 'utf8');
  validateLocalScript('/install', installText);
  validateLocalScript('/link', linkText);

  assert.throws(() => validateLocalScript('/install', ''), /empty/);
  assert.throws(() => validateLocalScript('/install', '<html>404</html>'), /#!\/bin\/sh/);
  assert.throws(
    () => validateLocalScript('/link', '#!/bin/sh\nmain() { echo hi; }\n'),
    /main "\$@"/,
  );
});

test('canonicalPath, applyRules, isFileLike, and isLocallyOwned behave as specified', () => {
  assert.equal(canonicalPath('/'), '/');
  assert.equal(canonicalPath('/tools//wt/readme'), '/tools/wt/readme/');
  assert.equal(canonicalPath('/llms.txt'), '/llms.txt');

  assert.equal(applyRules(DEFAULT_REDIRECT_RULES, '/tools/run-kit/gui'), '/docs/gui/');
  assert.equal(applyRules(DEFAULT_REDIRECT_RULES, '/tools/hexokit/overview'), '/docs/');
  assert.equal(applyRules(DEFAULT_REDIRECT_RULES, '/tools/wt/readme'), '/wt/readme/');
  assert.equal(applyRules(DEFAULT_REDIRECT_RULES, '/getting-started/install/'), '/toolkit/install/');
  assert.equal(applyRules(DEFAULT_REDIRECT_RULES, '/foo.png'), '/foo.png');

  assert.equal(isFileLike('/llms.txt'), true);
  assert.equal(isFileLike('/wt/'), false);

  assert.equal(isLocallyOwned('/install'), true);
  assert.equal(isLocallyOwned('/install/'), true);
  assert.equal(isLocallyOwned('/link'), true);
  assert.equal(isLocallyOwned('/versions.json'), true);
  assert.equal(isLocallyOwned('/oauth/linear/callback'), true);
  assert.equal(isLocallyOwned('/oauth/linear/callback/'), true);
  assert.equal(isLocallyOwned('/llms.txt'), false);
});

test('validateMap ignores map.keep and enforces origin, traversal, owned-path, and equivalence rules', () => {
  validateMap(SAMPLE_MAP);
  validateMap(mapWith({ keep: [] }));
  const withoutKeep = mapWith({});
  delete withoutKeep.keep;
  validateMap(withoutKeep);

  assert.throws(() => validateMap(mapWith({ schema: 2 })), /schema/);
  assert.throws(() => validateMap(mapWith({ to: 'https://example.com' })), /to must be/);

  const badTraverse = mapWith({});
  badTraverse.redirects['/../../etc/'] = 'https://hexokit.com/../../etc/';
  assert.throws(() => validateMap(badTraverse), /dot segment/);

  const collidesOwned = mapWith({});
  collidesOwned.redirects['/link/'] = 'https://hexokit.com/link/';
  assert.throws(() => validateMap(collidesOwned), /locally owned/);

  const collidesOAuth = mapWith({});
  collidesOAuth.redirects['/oauth/linear/callback/'] = 'https://hexokit.com/oauth/linear/callback/';
  assert.throws(() => validateMap(collidesOAuth), /locally owned/);

  const badEquiv = mapWith({});
  badEquiv.redirects['/wt/'] = 'https://hexokit.com/other/';
  assert.throws(() => validateMap(badEquiv), /equivalence invariant/);

  assert.throws(
    () => validateMap(mapWith({ rules: DEFAULT_REDIRECT_RULES.slice(0, -1) })),
    /identity catch-all/,
  );
});

test('buildFallbackMap and mergeFloorPaths cover committed floor paths cleanly', async () => {
  const floorText = await readFile(REPO_FLOOR_PATH, 'utf8');
  const fallback = buildFallbackMap(floorText);
  validateMap(fallback);
  assert.equal(fallback.redirects['/'], 'https://hexokit.com/');
  assert.equal(fallback.redirects['/run-kit/gui/'], 'https://hexokit.com/docs/gui/');
  assert.equal(fallback.redirects['/tools/wt/readme/'], 'https://hexokit.com/wt/readme/');
  assert.equal(fallback.redirects['/getting-started/install/'], 'https://hexokit.com/toolkit/install/');
  assert.equal(fallback.redirects['/install'], undefined);
  assert.equal(fallback.redirects['/versions.json'], undefined);

  const { map: merged, supplemented } = mergeFloorPaths(SAMPLE_MAP, '/\n/wt/\n/fab-kit/fkf/\n/install\n');
  assert.deepEqual(supplemented, ['/fab-kit/fkf/']);
  assert.equal(merged.redirects['/fab-kit/fkf/'], 'https://hexokit.com/fab-kit/fkf/');
});

test('validateAgentCopy accepts text and rejects empty or HTML bodies', () => {
  validateAgentCopy('/llms.txt', '# HexoKit\n');
  assert.throws(() => validateAgentCopy('/llms.txt', ''), /empty or HTML/);
  assert.throws(() => validateAgentCopy('/llms.txt', '  <html>404</html>'), /empty or HTML/);
});

test('renderStub escapes hostile targets in HTML and JS contexts', () => {
  const target = 'https://hexokit.com/x/"<script>&/';
  const html = renderStub(target);
  assert.ok(!html.includes(`content="0; url=${target}"`));
  assert.match(html, /&quot;&lt;script&gt;&amp;/);
  assert.match(html, /location\.replace\("https:\/\/hexokit\.com\/x\/\\"\\u003cscript>&\/"\)/);
  assert.doesNotMatch(html, /noindex/);
});

test('render404 resolves sample paths via inline script', () => {
  const html = render404(SAMPLE_MAP.to, SAMPLE_MAP.rules);
  const script = html.match(/<script>\n([\s\S]*?)\n<\/script>/)[1];
  const cases = [
    ['/tools/run-kit/gui', '', '', 'https://hexokit.com/docs/gui/'],
    ['/tools/wt/readme', '', '', 'https://hexokit.com/wt/readme/'],
    ['/getting-started/install/', '?x=1', '#top', 'https://hexokit.com/toolkit/install/?x=1#top'],
  ];
  for (const [pathname, search, hash, expected] of cases) {
    const link = {};
    const replaced = [];
    vm.runInNewContext(script, {
      location: { pathname, search, hash, replace: (url) => replaced.push(url) },
      document: { getElementById: () => link },
    });
    assert.deepEqual(replaced, [expected]);
    assert.equal(link.href, expected);
    assert.equal(link.textContent, expected);
  }
});

test('renderSecurityTxt emits shll.ai canonical with 6-month expiry', () => {
  const text = renderSecurityTxt(new Date('2026-12-17T00:00:00.000Z'));
  assert.match(text, /Contact: https:\/\/github\.com\/shllai\/\.github\/security\/advisories\/new/);
  assert.match(text, /Canonical: https:\/\/shll\.ai\/\.well-known\/security\.txt/);
  assert.match(text, /Policy: https:\/\/github\.com\/shllai\/\.github\/blob\/main\/SECURITY\.md/);
  assert.match(text, /Expires: 2027-06-17T00:00:00\.000Z/);
});

/** Build a minimal mock DOM for testing the Linear OAuth callback script hermetically. */
function makeOAuthDom(url, { clipboardWrite, execCommandResult = true } = {}) {
  const parsed = new URL(url);
  const elements = new Map();
  const makeEl = (id, { hidden = false, textContent = '' } = {}) => {
    const listeners = new Map();
    const el = {
      id,
      hidden,
      value: '',
      textContent,
      className: '',
      attributes: {},
      selected: false,
      focused: false,
      set innerHTML(_) {
        throw new Error(`innerHTML must never be used (touched on #${id})`);
      },
      setAttribute(name, val) {
        this.attributes[name] = val;
      },
      addEventListener(type, fn) {
        listeners.set(type, fn);
      },
      async trigger(type) {
        const fn = listeners.get(type);
        if (fn) await fn();
      },
      focus() {
        this.focused = true;
      },
      select() {
        this.selected = true;
      },
      setSelectionRange() {},
    };
    elements.set(id, el);
    return el;
  };

  makeEl('view-success', { hidden: true });
  makeEl('view-error', { hidden: true });
  makeEl('view-empty', { hidden: false });
  makeEl('callback-url');
  makeEl('copy-url', { textContent: 'Copy callback URL' });
  makeEl('copy-url-status');
  makeEl('auth-code');
  makeEl('copy-code', { textContent: 'Copy code' });
  makeEl('copy-code-status');
  makeEl('state-row', { hidden: true });
  makeEl('auth-state');
  makeEl('error-code');
  makeEl('error-description', { hidden: true });

  const appended = [];
  const execCommands = [];
  const replaceStateCalls = [];
  const locationObj = {
    href: parsed.href,
    pathname: parsed.pathname,
    search: parsed.search,
    hash: parsed.hash,
  };
  const historyObj = {
    replaceState(state, title, nextUrl) {
      replaceStateCalls.push([{ ...state }, title, nextUrl]);
      locationObj.search = '';
      locationObj.hash = '';
      locationObj.href = `${parsed.origin}${nextUrl}`;
    },
  };
  const documentObj = {
    getElementById: (id) => {
      if (!elements.has(id)) throw new Error(`unexpected getElementById('${id}')`);
      return elements.get(id);
    },
    createElement: (tag) => makeEl(`created-${tag}-${appended.length}`),
    body: {
      appendChild(node) {
        appended.push(node);
      },
      removeChild(node) {
        node.removed = true;
      },
    },
    execCommand(cmd) {
      execCommands.push(cmd);
      return execCommandResult;
    },
  };
  const navigatorObj = clipboardWrite ? { clipboard: { writeText: clipboardWrite } } : {};
  const context = {
    window: { location: locationObj },
    location: locationObj,
    history: historyObj,
    document: documentObj,
    navigator: navigatorObj,
    URLSearchParams,
    setTimeout: () => 1,
    clearTimeout: () => {},
  };
  return { context, elements, replaceStateCalls, appended, execCommands };
}

test('renderLinearOAuthCallback enforces strict CSP, noindex, no external requests, and no unsafe sinks', () => {
  const html = renderLinearOAuthCallback();
  assert.ok(html.includes(`<meta http-equiv="Content-Security-Policy" content="${LINEAR_OAUTH_CALLBACK_CSP}">`));
  assert.ok(html.includes('<meta name="robots" content="noindex, nofollow">'));
  assert.match(html, /:root\{color-scheme:light dark/);
  assert.match(html, /<details id="raw-code-details">/);
  assert.doesNotMatch(html, /<details[^>]*\bopen\b/);
  assert.match(html, /Linear authorization complete — copy the callback URL below and paste it back into HexoKit or Grid/);

  assert.doesNotMatch(html, /\bsrc=|href="https?:|@import|url\(/i);
  assert.doesNotMatch(html, /http-equiv="refresh"|location\.replace|location\.assign|location\.href\s*=|window\.open/i);
  assert.doesNotMatch(html, /\bfetch\(|XMLHttpRequest|WebSocket|sendBeacon/);
  assert.doesNotMatch(html, /innerHTML|outerHTML|insertAdjacentHTML|document\.write|\beval\(|new Function/);
});

test('renderLinearOAuthCallback script handles success, scrubs URL after capture, and copies via clipboard', async () => {
  const html = renderLinearOAuthCallback();
  const script = html.match(/<script>\n([\s\S]*?)\n<\/script>/)[1];
  const fullUrl = 'https://shll.ai/oauth/linear/callback/?code=lin_code_123&state=st_456';
  const copied = [];
  const dom = makeOAuthDom(fullUrl, {
    clipboardWrite: async (text) => {
      copied.push(text);
    },
  });

  vm.runInNewContext(script, dom.context);

  assert.deepEqual(dom.replaceStateCalls, [[{}, '', '/oauth/linear/callback/']]);
  assert.equal(dom.context.window.location.search, '');
  assert.equal(dom.elements.get('view-success').hidden, false);
  assert.equal(dom.elements.get('view-error').hidden, true);
  assert.equal(dom.elements.get('view-empty').hidden, true);
  assert.equal(dom.elements.get('callback-url').value, fullUrl);
  assert.equal(dom.elements.get('auth-code').value, 'lin_code_123');
  assert.equal(dom.elements.get('auth-state').textContent, 'st_456');
  assert.equal(dom.elements.get('state-row').hidden, false);

  await dom.elements.get('callback-url').trigger('click');
  assert.equal(dom.elements.get('callback-url').selected, true);

  await dom.elements.get('copy-url').trigger('click');
  assert.deepEqual(copied, [fullUrl]);
  assert.equal(dom.elements.get('copy-url').textContent, 'Copied!');

  await dom.elements.get('copy-code').trigger('click');
  assert.deepEqual(copied, [fullUrl, 'lin_code_123']);
  assert.equal(dom.elements.get('copy-code').textContent, 'Copied!');
});

test('renderLinearOAuthCallback falls back to textarea copy when navigator.clipboard is unavailable or rejects', async () => {
  const html = renderLinearOAuthCallback();
  const script = html.match(/<script>\n([\s\S]*?)\n<\/script>/)[1];
  const fullUrl = 'https://shll.ai/oauth/linear/callback/?code=fallback_code';
  const dom = makeOAuthDom(fullUrl, {
    clipboardWrite: async () => {
      throw new Error('clipboard denied');
    },
  });

  vm.runInNewContext(script, dom.context);
  await dom.elements.get('copy-url').trigger('click');

  assert.deepEqual(dom.execCommands, ['copy']);
  assert.equal(dom.appended.length, 1);
  assert.equal(dom.appended[0].value, fullUrl);
  assert.equal(dom.appended[0].removed, true);
  assert.equal(dom.elements.get('copy-url').textContent, 'Copied!');
});

test('renderLinearOAuthCallback handles error responses and empty direct visits safely', () => {
  const html = renderLinearOAuthCallback();
  const script = html.match(/<script>\n([\s\S]*?)\n<\/script>/)[1];

  const errDom = makeOAuthDom(
    'https://shll.ai/oauth/linear/callback/?error=access_denied&error_description=User+cancelled+authorization',
  );
  vm.runInNewContext(script, errDom.context);
  assert.deepEqual(errDom.replaceStateCalls, [[{}, '', '/oauth/linear/callback/']]);
  assert.equal(errDom.elements.get('view-error').hidden, false);
  assert.equal(errDom.elements.get('view-success').hidden, true);
  assert.equal(errDom.elements.get('view-empty').hidden, true);
  assert.equal(errDom.elements.get('error-code').textContent, 'access_denied');
  assert.equal(errDom.elements.get('error-description').textContent, 'User cancelled authorization');
  assert.equal(errDom.elements.get('error-description').hidden, false);

  const errNoDescDom = makeOAuthDom('https://shll.ai/oauth/linear/callback/?error=server_error');
  vm.runInNewContext(script, errNoDescDom.context);
  assert.equal(errNoDescDom.elements.get('error-code').textContent, 'server_error');
  assert.equal(errNoDescDom.elements.get('error-description').hidden, true);

  const emptyDom = makeOAuthDom('https://shll.ai/oauth/linear/callback/');
  vm.runInNewContext(script, emptyDom.context);
  assert.deepEqual(emptyDom.replaceStateCalls, []);
  assert.equal(emptyDom.elements.get('view-empty').hidden, false);
  assert.equal(emptyDom.elements.get('view-success').hidden, true);
  assert.equal(emptyDom.elements.get('view-error').hidden, true);
});

test('renderLinearOAuthCallback renders XSS payloads strictly via textContent and .value', () => {
  const html = renderLinearOAuthCallback();
  const script = html.match(/<script>\n([\s\S]*?)\n<\/script>/)[1];

  const xssCode = '<img src=x onerror=alert(1)>';
  const xssState = '"><script>alert(2)</script>';
  const codeUrl = `https://shll.ai/oauth/linear/callback/?code=${encodeURIComponent(xssCode)}&state=${encodeURIComponent(xssState)}`;
  const codeDom = makeOAuthDom(codeUrl);
  vm.runInNewContext(script, codeDom.context);
  assert.equal(codeDom.elements.get('auth-code').value, xssCode);
  assert.equal(codeDom.elements.get('auth-state').textContent, xssState);
  assert.equal(codeDom.elements.get('callback-url').value, codeUrl);

  const xssErr = '<script>alert(3)</script>';
  const xssDesc = '<svg onload=alert(4)>';
  const errUrl = `https://shll.ai/oauth/linear/callback/?error=${encodeURIComponent(xssErr)}&error_description=${encodeURIComponent(xssDesc)}`;
  const errDom = makeOAuthDom(errUrl);
  vm.runInNewContext(script, errDom.context);
  assert.equal(errDom.elements.get('error-code').textContent, xssErr);
  assert.equal(errDom.elements.get('error-description').textContent, xssDesc);
});

const execFileAsync = promisify(execFile);

async function startServer(handler) {
  const server = http.createServer(handler);
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  return { server, origin: `http://127.0.0.1:${server.address().port}` };
}

async function startMockGitHubApi(releases = SAMPLE_RELEASES, overrides = {}) {
  const requests = [];
  const { server, origin } = await startServer((req, res) => {
    requests.push({ url: req.url, auth: req.headers.authorization ?? '' });
    if (overrides[req.url]) {
      overrides[req.url](req, res);
      return;
    }
    const match = req.url?.match(/^\/repos\/shllai\/([^/]+)\/releases\/latest$/);
    if (match && releases[match[1]] !== undefined) {
      res.writeHead(200, { 'content-type': 'application/json' });
      res.end(JSON.stringify({ tag_name: releases[match[1]] }));
      return;
    }
    res.writeHead(404).end('not found');
  });
  return { server, origin, requests };
}

async function startMockHexokit(routes) {
  const requests = [];
  const { server, origin } = await startServer((req, res) => {
    requests.push(req.url);
    const entry = routes[req.url];
    if (typeof entry === 'function') {
      entry(req, res);
      return;
    }
    if (entry === undefined) {
      res.writeHead(404).end('not found');
      return;
    }
    res.writeHead(200).end(entry);
  });
  return { server, origin, requests };
}

async function runBuild(args, env = {}) {
  try {
    const { stdout, stderr } = await execFileAsync(process.execPath, [BUILD, ...args], {
      encoding: 'utf8',
      env: { ...process.env, GITHUB_TOKEN: '', ...env },
    });
    return { status: 0, stdout, stderr };
  } catch (err) {
    return { status: err.code ?? 1, stdout: err.stdout ?? '', stderr: err.stderr ?? String(err) };
  }
}

test('integration: happy path emits full site, deduplicates GitHub API, forwards token, and NEVER fetches map.keep', async (t) => {
  const gh = await startMockGitHubApi();
  // Intentionally 404 on /install, /link, and /versions.json while advertising map.keep.
  const hexokit = await startMockHexokit({
    '/shll-ai-redirects.json': JSON.stringify({
      ...SAMPLE_MAP,
      keep: ['/install', '/versions.json', '/link'],
    }),
    '/llms.txt': '# HexoKit\n',
    '/llms-full.txt': '# HexoKit Full\n',
  });
  const tmp = await mkdtemp(path.join(tmpdir(), 'shll-pages-happy-'));
  t.after(async () => {
    gh.server.close();
    hexokit.server.close();
    await rm(tmp, { recursive: true, force: true });
  });

  const out = path.join(tmp, 'dist');
  const floor = path.join(tmp, 'floor.txt');
  await writeFile(floor, '/\n/run-kit/gui/\n/tools/wt/readme/\n/install\n/versions.json\n');

  const res = await runBuild(
    ['--out', out, '--origin', hexokit.origin, '--github-api', gh.origin, '--floor', floor],
    { GITHUB_TOKEN: 'test-secret-token' },
  );
  assert.equal(res.status, 0, res.stderr);
  assert.match(res.stdout, /12 tools.*2 agent copies/);

  // map.keep isolation: hexokit.com must NEVER be asked for locally owned endpoints.
  for (const forbidden of ['/install', '/link', '/versions.json']) {
    assert.ok(!hexokit.requests.includes(forbidden), `hexokit.com must not receive request for ${forbidden}`);
  }
  assert.ok(hexokit.requests.every((reqPath) => !reqPath.startsWith('/oauth/')));

  // GitHub API: 11 unique repos (run-kit shares hexokit), Bearer token forwarded.
  assert.equal(gh.requests.length, 11);
  assert.ok(gh.requests.every((r) => r.auth === 'Bearer test-secret-token'));

  // Emitted artifacts match local sources & schema-1 versions.json.
  assert.equal(await readFile(path.join(out, 'CNAME'), 'utf8'), 'shll.ai\n');
  assert.equal(await readFile(path.join(out, 'install'), 'utf8'), await readFile(REPO_INSTALL_PATH, 'utf8'));
  assert.equal(await readFile(path.join(out, 'link'), 'utf8'), await readFile(REPO_LINK_PATH, 'utf8'));
  assert.equal(await readFile(path.join(out, 'llms.txt'), 'utf8'), '# HexoKit\n');
  assert.equal(await readFile(path.join(out, 'llms-full.txt'), 'utf8'), '# HexoKit Full\n');
  assert.equal(await readFile(path.join(out, 'robots.txt'), 'utf8'), 'User-agent: *\nAllow: /\n');
  assert.match(await readFile(path.join(out, '.well-known', 'security.txt'), 'utf8'), /https:\/\/shll\.ai/);
  assert.match(await readFile(path.join(out, 'index.html'), 'utf8'), /https:\/\/hexokit\.com\//);
  assert.match(await readFile(path.join(out, '404.html'), 'utf8'), /"to":"https:\/\/hexokit\.com"/);

  const callbackHtml = await readFile(path.join(out, LINEAR_OAUTH_CALLBACK_PATH), 'utf8');
  assert.equal(callbackHtml, renderLinearOAuthCallback());
  assert.ok(callbackHtml.includes(`<meta http-equiv="Content-Security-Policy" content="${LINEAR_OAUTH_CALLBACK_CSP}">`));
  assert.ok(callbackHtml.includes('<meta name="robots" content="noindex, nofollow">'));

  const manifest = JSON.parse(await readFile(path.join(out, 'versions.json'), 'utf8'));
  assert.equal(manifest.schema, 1);
  assert.equal(manifest.tools.hexokit.latest, '4.0.1');
  assert.equal(manifest.tools['run-kit'].latest, '4.0.1');
  assert.equal(manifest.tools['run-kit'].formula, 'hexokit');
  assert.equal(manifest.tools.shll.notify, 'patch');
});

test('integration: GitHub API 500 or malformed semver fails closed before writing dist/', async (t) => {
  const ghError = await startMockGitHubApi(SAMPLE_RELEASES, {
    '/repos/shllai/gig/releases/latest': (_req, res) => res.writeHead(500).end('boom'),
  });
  const ghBadVer = await startMockGitHubApi({ ...SAMPLE_RELEASES, hexokit: 'nightly' });
  const hexokit = await startMockHexokit({ '/shll-ai-redirects.json': JSON.stringify(SAMPLE_MAP) });
  const tmp = await mkdtemp(path.join(tmpdir(), 'shll-pages-fail-gh-'));
  t.after(async () => {
    ghError.server.close();
    ghBadVer.server.close();
    hexokit.server.close();
    await rm(tmp, { recursive: true, force: true });
  });

  const out = path.join(tmp, 'dist');
  const r1 = await runBuild(['--out', out, '--origin', hexokit.origin, '--github-api', ghError.origin]);
  assert.notEqual(r1.status, 0);
  assert.match(r1.stderr, /HTTP 500/);
  assert.deepEqual(await readdir(tmp), []);

  const r2 = await runBuild(['--out', out, '--origin', hexokit.origin, '--github-api', ghBadVer.origin]);
  assert.notEqual(r2.status, 0);
  assert.match(r2.stderr, /invalid semver/);
  assert.deepEqual(await readdir(tmp), []);
});

test('integration: truncated local script fails closed before writing dist/', async (t) => {
  const gh = await startMockGitHubApi();
  const hexokit = await startMockHexokit({});
  const tmp = await mkdtemp(path.join(tmpdir(), 'shll-pages-fail-script-'));
  t.after(async () => {
    gh.server.close();
    hexokit.server.close();
    await rm(tmp, { recursive: true, force: true });
  });

  const badLink = path.join(tmp, 'link.sh');
  await writeFile(badLink, '#!/bin/sh\nmain() { echo truncated; }\n');
  const out = path.join(tmp, 'dist');

  const res = await runBuild([
    '--out',
    out,
    '--origin',
    hexokit.origin,
    '--github-api',
    gh.origin,
    '--link',
    badLink,
  ]);
  assert.notEqual(res.status, 0);
  assert.match(res.stderr, /main "\$@"/);
  assert.deepEqual(await readdir(tmp), ['link.sh']);
});

test('integration: hexokit.com outage or 302 falls back to committed floor without blocking versions.json', async (t) => {
  const gh = await startMockGitHubApi();
  const hexokitDown = await startMockHexokit({
    '/shll-ai-redirects.json': (_req, res) => res.writeHead(302, { location: 'https://example.com/' }).end(),
    '/llms.txt': (_req, res) => res.writeHead(503).end('unavailable'),
    '/llms-full.txt': '<html>502 Bad Gateway</html>',
  });
  const tmp = await mkdtemp(path.join(tmpdir(), 'shll-pages-fallback-'));
  t.after(async () => {
    gh.server.close();
    hexokitDown.server.close();
    await rm(tmp, { recursive: true, force: true });
  });

  const out = path.join(tmp, 'dist');
  const res = await runBuild(['--out', out, '--origin', hexokitDown.origin, '--github-api', gh.origin]);
  assert.equal(res.status, 0, res.stderr);
  assert.match(res.stdout, /fallback map/);
  assert.match(res.stderr, /falling back to committed floor/);

  const entries = await readdir(out);
  assert.ok(entries.includes('versions.json'));
  assert.ok(entries.includes('install'));
  assert.ok(entries.includes('link'));
  assert.ok(entries.includes('CNAME'));
  assert.ok(entries.includes('index.html'));
  assert.ok(entries.includes('404.html'));
  assert.ok(entries.includes('robots.txt'));
  assert.ok(!entries.includes('llms.txt'));
  assert.ok(!entries.includes('llms-full.txt'));

  const manifest = JSON.parse(await readFile(path.join(out, 'versions.json'), 'utf8'));
  assert.equal(manifest.schema, 1);
  assert.equal(manifest.tools.hexokit.latest, '4.0.1');
  const rootStub = await readFile(path.join(out, 'index.html'), 'utf8');
  assert.match(rootStub, /content="0; url=https:\/\/hexokit\.com\/"/);
  const guiStub = await readFile(path.join(out, 'run-kit', 'gui', 'index.html'), 'utf8');
  assert.match(guiStub, /content="0; url=https:\/\/hexokit\.com\/docs\/gui\/"/);
  const callbackHtml = await readFile(path.join(out, LINEAR_OAUTH_CALLBACK_PATH), 'utf8');
  assert.equal(callbackHtml, renderLinearOAuthCallback());
});
