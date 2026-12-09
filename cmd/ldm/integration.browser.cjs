// Development-only browser checks of the real CLI assembly against fake Linear.
// No browser API mocks, real credentials or production test flags are involved.
const {test, before, after} = require('node:test');
const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {once} = require('node:events');
const {createConnection} = require('node:net');
const path = require('node:path');
const {readFileSync} = require('node:fs');
const {chromium} = require(process.env.LDM_PLAYWRIGHT_MODULE || '../../web/tests/node_modules/playwright');
const secret = 'lin_api_SYNTHETIC_I1_ONLY';
let browser;
before(async () => { browser = await chromium.launch({headless: true}); });
after(async () => { await browser?.close(); });
const fixture = name => JSON.parse(readFileSync(path.join(__dirname, '../../internal/fixtures/data', name + '.json')));
async function open(t, scenario) {
  const child = spawn(process.env.LDM_INTEGRATION_BINARY || path.join(__dirname, '../../bin/ldm-integration.test'), ['-test.run=^TestIntegrationBrowser$', '-test.timeout=90s'], {
    env: {...process.env, LDM_INTEGRATION_BROWSER: '1', LDM_INTEGRATION_SCENARIO: scenario},
  });
  let output = '';
  child.stdout.on('data', chunk => { output += chunk; });
  child.stderr.on('data', chunk => { output += chunk; });
  const exited = once(child, 'exit');
  let context;
  t.after(async () => {
    // Node runs these hooks in registration order. Close browser connections
    // before asking Go to drain them, including speculative idle sockets.
    try {
      await context?.close();
    } finally {
      if (child.exitCode === null) child.kill('SIGTERM');
      const timer = setTimeout(() => child.kill('SIGKILL'), 8000);
      try {
        const [code, signal] = await exited;
        assert.equal(code, 0, `Harness exit: ${code}/${signal}: ${output}`);
        assert.ok(!output.includes(secret), 'No credential in recorded logs');
      } finally {
        clearTimeout(timer);
      }
    }
  });
  const url = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('Startup timeout: ' + output)), 10000);
    child.on('error', error => { clearTimeout(timer); reject(error); });
    child.on('exit', () => { clearTimeout(timer); reject(new Error('Startup failed: ' + output)); });
    child.stdout.on('data', () => {
      const match = output.match(/http:\/\/127\.0\.0\.1:\d+/);
      if (match) { clearTimeout(timer); resolve(match[0]); }
    });
  });
  context = await browser.newContext({viewport: {width: 1440, height: 1100}, timezoneId: 'Australia/Brisbane'});
  const page = await context.newPage(), errors = [], bodies = [], requests = [];
  page.setDefaultTimeout(10000);
  page.on('pageerror', error => errors.push(error.message));
  page.on('request', request => requests.push({url: request.url(), headers: request.headers(), body: request.postData()}));
  page.on('response', response => { if (response.url().includes('/api/')) bodies.push(response.text().catch(() => '')); });
  t.after(async () => {
    const payloads = await Promise.all(bodies);
    assert.ok(payloads.some(body => body.includes('"nodes"')), 'Inspected a completed map response');
    assert.ok(payloads.every(body => !body.includes(secret)), 'No credential in browser responses');
    assert.ok(!JSON.stringify(requests).includes(secret), 'No credential in browser requests');
    assert.ok(requests.every(request => new URL(request.url).origin === url), 'All browser requests stay on the local origin');
    assert.deepEqual(errors, []);
  });
  await page.goto(url);
  await ready(page);
  assert.equal(await page.locator('#source').isHidden(), true);
  assert.equal(await page.evaluate(() => window.ldm.getState().demo), null);
  await choose(page, 'team', 'team-a'); await ready(page);
  await choose(page, 'project', 'project-a'); await ready(page);
  await check(page, 'All (*)'); await laidOut(page);
  return page;
}
const expandFilters = async page => { if (await page.locator('#scope-fields').isHidden()) await page.locator('#scope-toggle').click(); };
const check = async (page, name) => { await expandFilters(page); await page.getByLabel(name, {exact: true}).check(); await page.locator('#load').click(); };
const choose = async (page, id, value) => { await expandFilters(page); await page.locator(`#${id}`).selectOption(value); };
const ready = page => page.waitForFunction(() => window.ldm?.getState().phase === 'ready');
const laidOut = page => page.waitForFunction(() => window.ldm?.getState().phase === 'ready' && document.getElementById('map').dataset.layoutState === 'ready');
const primary = page => page.evaluate(() => window.ldm.getState().snapshot.nodes.filter(n => n.scope === 'primary').map(n => n.id));
const waitPrimary = (page, ids) => page.waitForFunction(ids => {
  const s = window.ldm.getState();
  return s.phase === 'ready' && document.getElementById('map').dataset.layoutState === 'ready' && JSON.stringify(s.snapshot.nodes.filter(n => n.scope === 'primary').map(n => n.id)) === JSON.stringify(ids);
}, ids);

test('assembled authenticated services render real analysis, direct details, refresh and saved selection', async t => {
  const page = await open(t, 'reference'), expected = fixture('reference').cases[0].expected;
  const snapshot = await page.evaluate(() => window.ldm.getState().snapshot);
  assert.equal(snapshot.meta.source, 'linear'); // Fake upstream; production loader provenance.
  for (const key of ['nodes', 'edges', 'counts', 'cycles']) assert.deepEqual(snapshot[key], expected[key]);
  assert.equal(await page.locator('.card').count(), expected.nodes.length);
  assert.equal(await page.locator('.edge').count(), expected.edges.length);
  await page.locator('#issue-i14').focus();
  assert.equal(await page.locator('.edge[data-highlight=incoming]').count(), 0, 'Focus alone does not select');
  await page.keyboard.press('Enter');
  assert.equal(await page.locator('.edge[data-highlight=incoming], .edge[data-highlight=outgoing]').count(), 0, 'Completed links are not active blockers');
  assert.deepEqual(await page.locator('.card[data-relation=satisfied]').evaluateAll(cards => cards.map(c => c.dataset.issueId).sort()), ['i3', 'i5', 'i6', 'i8', 'i9']);
  assert.equal(await page.locator('.card[data-relation=satisfied].focus-dimmed').count(), 5);
  await page.locator('#focus-view').uncheck();
  const ancestors = new Set(['i14', 'i3', 'i5', 'i6', 'i8', 'i9']);
  const doneLinks = expected.edges.filter(e => ancestors.has(e.target) || e.source === 'i14');
  assert.deepEqual(await page.locator('.edge[data-highlight=satisfied]').evaluateAll(edges => edges.map(e => e.dataset.edgeId).sort()), doneLinks.map(e => e.id).sort());
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
  assert.equal(await page.locator('#detail-title').innerText(), expected.nodes.find(n => n.id === 'i14').issue.title);
  assert.equal(await page.locator('#details').isVisible(), true);
  await page.locator('#refresh').click();
  await page.waitForFunction(old => window.ldm.getState().phase === 'ready' && window.ldm.getState().snapshot.meta.fetchedAt !== old, snapshot.meta.fetchedAt);
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'i14');
  const saved = await page.request.get(new URL('/api/v1/preferences', page.url()).href);
  assert.deepEqual((await saved.json()).selection, expected.selection);
  await page.reload(); await laidOut(page);
  assert.deepEqual(await primary(page), expected.nodes.filter(n => n.scope === 'primary').map(n => n.id));
});

test('assembled loader applies All, milestone OR, No milestone and strict team scope', async t => {
  const page = await open(t, 'no-milestone');
  assert.deepEqual(await primary(page), ['a', 'b', 'n']);
  await check(page, 'Foundation'); await waitPrimary(page, ['a']);
  await check(page, 'Delivery'); await waitPrimary(page, ['a', 'b']);
  await check(page, 'All (*)'); await waitPrimary(page, ['a', 'b', 'n']);
  await check(page, 'No milestone'); await waitPrimary(page, ['n']);
  await check(page, 'Foundation'); await waitPrimary(page, ['a', 'n']);
  await choose(page, 'team', 'team-b'); await ready(page);
  assert.equal(await page.locator('.card').count(), 0);
  await choose(page, 'project', 'project-a'); await ready(page);
  await check(page, 'All (*)'); await waitPrimary(page, ['other-team']);
});

test('assembled external and unavailable blockers remain labelled and disable incomplete chains', async t => {
  const page = await open(t, 'external-unreadable'), expected = fixture('external-unreadable').cases[0].expected;
  await check(page, 'Foundation'); await laidOut(page);
  const snapshot = await page.evaluate(() => window.ldm.getState().snapshot);
  assert.deepEqual(snapshot.nodes, expected.nodes);
  assert.deepEqual(snapshot.edges, expected.edges);
  assert.match(await page.locator('#warnings').innerText(), /Partial data/);
  await page.locator('#show-context').check(); await laidOut(page);
  const external = expected.nodes.find(n => n.scope === 'context');
  await page.locator('#issue-' + external.id).focus(); await page.keyboard.press('Enter');
  assert.match(await page.locator('#details').innerText(), /context/i);
});

test('assembled cycle analysis reaches the renderer without reversing edges', async t => {
  const page = await open(t, 'cycles'), expected = fixture('cycles').cases[0].expected;
  const arrows = await page.locator('.edge').evaluateAll(edges => edges.map(e => `${e.dataset.source}->${e.dataset.target}`).sort());
  assert.deepEqual(arrows, expected.edges.map(e => `${e.source}->${e.target}`).sort());
});

// Chromium can open speculative sockets without sending an HTTP request. Keep
// one such connection alive for the context's lifetime to exercise teardown.
test('browser teardown closes idle connections before stopping the server', async t => {
  const page = await open(t, 'reference');
  const url = new URL(page.url());
  const idle = createConnection({host: url.hostname, port: Number(url.port)});
  page.context().once('close', () => idle.destroy());
  t.after(() => idle.destroy());
  await once(idle, 'connect');
});

test('incremental milestone loading fetches only missing issues and caches subsequent toggles', async t => {
  const page = await open(t, 'no-milestone');
  await check(page, 'Foundation'); await waitPrimary(page, ['a']);
  await page.locator('#refresh').click(); await laidOut(page); // Begin a fresh cache with m1 only.
  const scopes = [];
  page.on('request', request => { if (request.url().endsWith('/map')) scopes.push(request.postDataJSON().selection); });
  await check(page, 'Delivery'); await waitPrimary(page, ['a','b']);
  assert.equal(scopes.length,1);
  assert.deepEqual(scopes[0].milestones, {mode:'explicit',ids:['m2'],includeNoMilestone:false});
  await expandFilters(page); await page.getByLabel('Delivery',{exact:true}).uncheck(); await page.locator('#load').click();
  await waitPrimary(page,['a']);
  await check(page,'Delivery'); await waitPrimary(page,['a','b']);
  assert.equal(scopes.length,1);
});
