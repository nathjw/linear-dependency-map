const {test, before, after} = require('node:test');
const assert = require('node:assert/strict');
const {spawn} = require('node:child_process');
const {readFileSync} = require('node:fs');
const path = require('node:path');
const {chromium} = require(process.env.LDM_PLAYWRIGHT_MODULE || 'playwright');
const fixtureData = name => JSON.parse(readFileSync(path.join(__dirname, '../../internal/fixtures/data', `${name}.json`)));
const clone = value => structuredClone(value);
const reply = (route, data, status = 200) => route.fulfill({status, contentType: 'application/json', body: JSON.stringify(data)});
const apiError = {contractVersion: 'ldm.v1', error: {code: 'service_unavailable', message: 'Unable to load application data.'}};
let browser;
before(async () => { browser = await chromium.launch({headless: true}); });
after(async () => { await browser?.close(); });
async function open(t, name = 'no-milestone', setup) {
  const server = spawn(process.env.LDM_BINARY || path.join(__dirname, '../../bin/ldm'), ['serve', '--fixture', name, '--port', '0', '--no-open']);
  let stderr = '';
  server.stderr.on('data', chunk => { stderr += chunk; });
  t.after(() => { server.kill('SIGTERM'); });
  const url = await new Promise((resolve, reject) => {
    let output = '';
    const timer = setTimeout(() => reject(new Error(`Server startup timeout: ${stderr}`)), 10000);
    server.on('error', error => { clearTimeout(timer); reject(error); });
    server.on('exit', code => { clearTimeout(timer); reject(new Error(`Server exited (${code}): ${stderr}`)); });
    server.stdout.on('data', chunk => { output += chunk; const match = output.match(/http:\/\/127\.0\.0\.1:\d+/); if (match) { clearTimeout(timer); resolve(match[0]); } });
  });
  const context = await browser.newContext({viewport: {width: 1440, height: 1100}, timezoneId: 'Australia/Brisbane'});
  t.after(() => context.close());
  const page = await context.newPage(), errors = [];
  page.setDefaultTimeout(6000);
  page.on('pageerror', error => errors.push(error.message));
  t.after(() => assert.deepEqual(errors, [], 'No uncaught browser errors'));
  if (setup) await setup(page);
  await page.goto(url);
  return page;
}
const waitState = (page, predicate) => page.waitForFunction(predicate);
const ready = page => waitState(page, () => window.ldm?.getState().phase === 'ready');
const ids = page => page.evaluate(() => window.ldm.getState().snapshot?.nodes.filter(n => n.scope === 'primary').map(n => n.id));
const check = (page, label) => page.getByLabel(label, {exact: true}).check();
const uncheck = (page, label) => page.getByLabel(label, {exact: true}).uncheck();
const waitPrimary = (page, expected) => page.waitForFunction(ids => {
  const s = window.ldm.getState();
  return s.phase === 'ready' && JSON.stringify(s.snapshot?.nodes.filter(n => n.scope === 'primary').map(n => n.id)) === JSON.stringify(ids);
}, expected);

// These use F0's real embedded Go API, not a frontend reimplementation of scope.
test('All, multiple milestones, No milestone, empty explicit selection and keyboard controls', async t => {
  const page = await open(t);
  await ready(page); assert.deepEqual(await ids(page), ['a', 'b', 'n']);
  await page.keyboard.press('Tab');
  assert.equal(await page.evaluate(() => document.activeElement.className), 'skip-link');
  assert.equal(await page.locator('.skip-link').evaluate(link => getComputedStyle(link).clipPath), 'none');
  await page.keyboard.press('Tab');
  assert.equal(await page.evaluate(() => document.activeElement.id), 'team');
  await page.getByLabel('All (*)', {exact: true}).focus();
  await page.keyboard.press('Space'); await ready(page);
  assert.equal(await page.locator('#map .card').count(), 0);
  assert.match(await page.locator('#status').innerText(), /Choose one or more milestones/);
  assert.equal(await page.locator('#refresh').isDisabled(), true);
  assert.equal(await page.evaluate(() => document.activeElement.checked), false);
  await check(page, 'Foundation'); await waitPrimary(page, ['a']);
  await check(page, 'Delivery'); await waitPrimary(page, ['a', 'b']);
  await check(page, 'All (*)'); await waitPrimary(page, ['a', 'b', 'n']);
  await check(page, 'No milestone'); await waitPrimary(page, ['n']);
  await check(page, 'Foundation'); await waitPrimary(page, ['a', 'n']);
  await uncheck(page, 'Foundation'); await uncheck(page, 'No milestone'); await ready(page);
  assert.equal(await page.evaluate(() => window.ldm.getState().selection), null);
});

test('team is a primary filter and changing parents resets dependent controls', async t => {
  const page = await open(t, 'shared-project'); await ready(page);
  assert.deepEqual(await ids(page), ['a']);
  await page.getByLabel('Team', {exact: true}).selectOption('team-b'); await ready(page);
  assert.equal(await page.locator('#project').inputValue(), '');
  assert.equal(await page.getByLabel('All (*)', {exact: true}).isDisabled(), true);
  assert.equal(await page.locator('#map .card').count(), 0);
  await page.getByLabel('Project', {exact: true}).selectOption('project-a'); await ready(page);
  assert.equal(await page.getByLabel('All (*)', {exact: true}).isChecked(), false);
  await check(page, 'All (*)'); await waitPrimary(page, ['b', 'c']);
  await page.getByLabel('Team', {exact: true}).selectOption('team-a'); await ready(page);
  assert.deepEqual(await page.locator('#project option').evaluateAll(options => options.map(o => o.value)), ['', 'project-a']);
});

for (const [kind, selection] of [
  ['team', {teamId: 'gone', projectId: 'project-a', milestones: {mode: 'all', ids: [], includeNoMilestone: true}}],
  ['project', {teamId: 'team-a', projectId: 'gone', milestones: {mode: 'all', ids: [], includeNoMilestone: true}}],
  ['milestones', {teamId: 'team-a', projectId: 'project-a', milestones: {mode: 'explicit', ids: ['m1', 'gone'], includeNoMilestone: true}}],
]) test(`invalid restored ${kind} requires a fresh choice and never broadens scope`, async t => {
  let maps = 0;
  const page = await open(t, 'no-milestone', async page => {
    await page.route('**/api/v1/preferences', route => route.request().method() === 'GET' ? reply(route, {contractVersion: 'ldm.v1', selection, review: {stateIdsByTeam: {}}}) : route.continue());
    page.on('request', request => { if (request.url().endsWith('/map')) maps++; });
  });
  await ready(page); assert.equal(maps, 0);
  assert.match(await page.locator('#restore-notice').innerText(), /deleted or inaccessible/);
  assert.equal(await page.locator('#refresh').isDisabled(), true);
  assert.equal(await page.evaluate(() => window.ldm.getState().snapshot), null);
});

test('preferences preserve review mapping, serialize writes and restore latest valid scope', async t => {
  let release, held = false, bodies = [];
  const page = await open(t, 'no-milestone'); await ready(page);
  await page.waitForLoadState('networkidle');
  await page.route('**/api/v1/preferences', async route => {
    const request = route.request();
    if (request.method() === 'GET') return reply(route, {contractVersion: 'ldm.v1', selection: fixtureData('no-milestone').cases[0].expected.selection, review: {stateIdsByTeam: {'team-a': ['custom-review']}}});
    const body = request.postDataJSON(); bodies.push(body);
    if (held) await new Promise(resolve => { release = resolve; });
    await reply(route, body);
  });
  await page.reload(); await ready(page); await page.waitForLoadState('networkidle');
  held = true;
  await check(page, 'Foundation'); await waitPrimary(page, ['a']);
  await check(page, 'All (*)'); await waitPrimary(page, ['a', 'b', 'n']);
  await check(page, 'No milestone'); await waitPrimary(page, ['n']);
  assert.equal(bodies.length, 2, 'Newer saves wait behind the in-flight write');
  const saved = page.waitForResponse(response => response.url().endsWith('/preferences') && response.request().method() === 'PUT' && response.request().postDataJSON().selection?.milestones.mode === 'explicit' && response.request().postDataJSON().selection?.milestones.ids.length === 0);
  held = false; release(); await saved;
  assert.equal(bodies.length, 3, 'Intermediate queued writes are coalesced');
  assert.deepEqual(bodies.at(-1).selection.milestones, {mode: 'explicit', ids: [], includeNoMilestone: true});
  assert.deepEqual(bodies.at(-1).review, {stateIdsByTeam: {'team-a': ['custom-review']}});
  await page.unroute('**/api/v1/preferences');
  await page.request.put(new URL('/api/v1/preferences', page.url()).href, {data: bodies.at(-1)});
  await page.reload(); await waitPrimary(page, ['n']);
});

test('preference read/write failures are visible and do not replace other settings', async t => {
  let writes = 0;
  const page = await open(t, 'no-milestone', async page => {
    await page.route('**/api/v1/preferences', route => { if (route.request().method() === 'PUT') writes++; return reply(route, apiError, 503); });
  });
  await ready(page);
  await page.getByLabel('Team', {exact: true}).selectOption('team-a'); await ready(page);
  await page.getByLabel('Project', {exact: true}).selectOption('project-a'); await ready(page);
  await check(page, 'All (*)'); await waitPrimary(page, ['a', 'b', 'n']);
  assert.equal(writes, 0); assert.match(await page.locator('#preference-notice').innerText(), /will not be saved/);
  await page.unroute('**/api/v1/preferences'); await page.reload(); await ready(page);
  await page.route('**/api/v1/preferences', route => reply(route, apiError, 503));
  await check(page, 'Foundation'); await waitPrimary(page, ['a']);
  await page.waitForFunction(() => document.getElementById('preference-notice').textContent.includes('Could not remember'));
});

test('initial loading, selector error and retry, and empty team/project catalogs', async t => {
  let release;
  const page = await open(t, 'no-milestone', async page => {
    await page.route('**/api/v1/teams', async route => { await new Promise(resolve => { release = resolve; }); await reply(route, apiError, 503); });
  });
  assert.equal(await page.locator('#team').isDisabled(), true);
  assert.match(await page.locator('#status').innerText(), /Loading teams/);
  release(); await waitState(page, () => window.ldm.getState().phase === 'error');
  await page.unroute('**/api/v1/teams'); await page.locator('#retry').click(); await ready(page);
  const meta = fixtureData('no-milestone').cases[0].expected.meta;
  await page.route('**/api/v1/projects?*', route => reply(route, {meta, data: []}));
  await page.locator('#team').selectOption('team-b'); await ready(page);
  assert.match(await page.locator('#status').innerText(), /No accessible projects/);
  await page.route('**/api/v1/teams', route => reply(route, {meta, data: []}));
  await page.reload(); await ready(page);
  assert.match(await page.locator('#status').innerText(), /No accessible teams/);
});

test('empty results, partial/stale metadata and selector uncertainty remain explicit', async t => {
  for (const name of ['empty', 'partial', 'stale']) {
    const page = await open(t, name); await ready(page);
    if (name === 'empty') assert.match(await page.locator('#map').innerText(), /No issues match this scope/);
    if (name === 'partial') {
      assert.match(await page.locator('#warnings').innerText(), /Partial data/);
      assert.match(await page.locator('#last-success').innerText(), /none yet/);
    }
    if (name === 'stale') assert.match(await page.locator('#warnings').innerText(), /Stale data/);
  }
  const page = await open(t, 'no-milestone', async page => {
    const f = fixtureData('no-milestone'), meta = clone(f.cases[0].expected.meta); meta.completeness.issues = false;
    await page.route('**/api/v1/teams', route => reply(route, {meta, data: f.catalog.teams}));
  });
  await ready(page); assert.match(await page.locator('#warnings').innerText(), /Partial data/);
});

test('failed refresh keeps same-scope data and timestamps, then recovers', async t => {
  const page = await open(t); await ready(page);
  const timestamp = await page.locator('#last-success').innerText();
  await page.route('**/api/v1/map', route => reply(route, apiError, 503));
  await page.locator('#refresh').click(); await waitState(page, () => window.ldm.getState().phase === 'error');
  assert.deepEqual(await ids(page), ['a', 'b', 'n']);
  assert.equal(await page.locator('#last-success').innerText(), timestamp);
  assert.match(await page.locator('#warnings').innerText(), /Stale data/);
  await page.unroute('**/api/v1/map'); await page.locator('#retry').click(); await ready(page);
  assert.equal(await page.locator('#warnings').innerText(), '');
  assert.match(await page.locator('#status').innerText(), /Refresh finished/);
});

test('late map response cannot replace a newer selection even if abort is ignored', async t => {
  let release;
  const page = await open(t, 'no-milestone', async page => {
    await page.addInitScript(() => {
      const fetch = window.fetch;
      window.fetch = (url, options = {}) => fetch(url, String(url).includes('/map') ? {...options, signal: undefined} : options);
    });
  });
  await ready(page);
  const f = fixtureData('no-milestone');
  await page.route('**/api/v1/map', async route => {
    const selection = route.request().postDataJSON().selection;
    if (selection.milestones.ids.includes('m1')) {
      await new Promise(resolve => { release = resolve; }); await reply(route, f.cases[1].expected);
    } else await route.continue();
  });
  await check(page, 'Foundation');
  await page.waitForFunction(() => window.ldm.getState().pending === 'map');
  await check(page, 'All (*)'); await waitPrimary(page, ['a', 'b', 'n']);
  const late = page.waitForResponse(response => response.url().endsWith('/map') && response.request().postDataJSON().selection.milestones.ids.includes('m1'));
  release(); await late; await page.waitForLoadState('networkidle');
  assert.deepEqual(await ids(page), ['a', 'b', 'n']);
  assert.equal(await page.getByLabel('All (*)', {exact: true}).isChecked(), true);
});

test('late project/milestone responses cannot repopulate controls for another parent', async t => {
  const page = await open(t, 'no-milestone', async page => {
    await page.addInitScript(() => { const fetch = window.fetch; window.aborts = 0; window.fetch = (url, options = {}) => { options.signal?.addEventListener('abort', () => window.aborts++); return fetch(url, {...options, signal: undefined}); }; });
  });
  await ready(page);
  let releaseProjects, releaseMilestones;
  await page.route('**/api/v1/projects?teamId=team-b', async route => { await new Promise(resolve => { releaseProjects = resolve; }); await route.continue(); });
  await page.locator('#team').selectOption('team-b');
  await page.locator('#team').selectOption('team-a'); await ready(page);
  const lateProjects = page.waitForResponse('**/api/v1/projects?teamId=team-b');
  releaseProjects(); await lateProjects; await page.waitForLoadState('networkidle');
  assert.deepEqual(await page.locator('#project option').evaluateAll(options => options.map(o => o.value)), ['', 'project-a']);
  await page.route('**/api/v1/milestones?projectId=project-a', async route => { await new Promise(resolve => { releaseMilestones = resolve; }); await route.continue(); });
  await page.locator('#project').selectOption('project-a');
  await page.locator('#team').selectOption(''); await ready(page);
  const lateMilestones = page.waitForResponse('**/api/v1/milestones?projectId=project-a');
  releaseMilestones(); await lateMilestones; await page.waitForLoadState('networkidle');
  assert.equal(await page.locator('#project').isDisabled(), true);
  assert.equal(await page.getByLabel('All (*)', {exact: true}).isDisabled(), true);
  assert.equal(await page.evaluate(() => window.ldm.getState().milestones.length), 0);
});

test('cancelling fetch protects state from a late success and allows retry', async t => {
  const page = await open(t, 'no-milestone', async page => {
    await page.addInitScript(() => { const fetch = window.fetch; window.aborts = 0; window.fetch = (url, options = {}) => { options.signal?.addEventListener('abort', () => window.aborts++); return fetch(url, {...options, signal: undefined}); }; });
  });
  await ready(page);
  let release;
  const changed = clone(fixtureData('no-milestone').cases[0].expected); changed.nodes[0].issue.title = 'Late result';
  await page.route('**/api/v1/map', async route => { await new Promise(resolve => { release = resolve; }); await reply(route, changed); });
  await page.locator('#refresh').click(); await page.locator('#cancel').click();
  assert.match(await page.locator('#status').innerText(), /Refresh cancelled/);
  assert.ok(await page.evaluate(() => window.aborts > 0), 'AbortSignal is cancelled as well as invalidating generation');
  const late = page.waitForResponse('**/api/v1/map');
  release(); await late; await page.waitForLoadState('networkidle');
  assert.equal(await page.locator('#map').innerText().then(text => text.includes('Late result')), false);
  await page.unroute('**/api/v1/map'); await page.locator('#retry').click(); await ready(page);
});

test('mismatched response selection and missing fixture cases produce actionable errors', async t => {
  const page = await open(t); await ready(page);
  await check(page, 'Delivery'); await waitState(page, () => window.ldm.getState().phase === 'error');
  assert.match(await page.locator('#status').innerText(), /no recorded output/);
  assert.equal(await page.locator('#map .card').count(), 0);
  await page.route('**/api/v1/map', route => reply(route, fixtureData('no-milestone').cases[1].expected));
  await check(page, 'All (*)'); await waitState(page, () => window.ldm.getState().phase === 'error');
  assert.match(await page.locator('#status').innerText(), /different scope/);
});

test('search and keyboard detail navigation preserve full titles, raw status and safe links', async t => {
  const f = fixtureData('no-milestone'), snapshot = clone(f.cases[0].expected);
  const issue = snapshot.nodes[0].issue;
  issue.title = 'Long title <img src=x onerror="window.pwned=true"> ' + 'Complete details remain readable. '.repeat(12);
  issue.state = {id: 'custom', name: 'Waiting for moonlight', type: 'future_unknown_type', color: 'red'};
  issue.assignee = {id: 'someone', name: '<script>window.pwned=true</script>'};
  issue.url = 'https://linear.app/example/issue/OAUTH-a';
  const page = await open(t, 'no-milestone', async page => { await page.route('**/api/v1/map', route => reply(route, snapshot)); });
  await ready(page);
  await page.locator('#search').fill('oauth-A');
  assert.equal(await page.locator('#map .card').count(), 1);
  await page.locator('#issue-a').focus(); await page.keyboard.press('Enter');
  assert.equal(await page.locator('#detail-title').textContent(), issue.title);
  assert.match(await page.locator('#detail-content').innerText(), /Waiting for moonlight \(future_unknown_type\)/);
  assert.match(await page.locator('#detail-content').innerText(), /<script>/);
  assert.equal(await page.locator('#details img, #details script').count(), 0);
  assert.equal(await page.evaluate(() => window.pwned), undefined);
  assert.equal(await page.evaluate(() => document.activeElement.id), 'detail-title');
  const link = page.getByRole('link', {name: 'Open in Linear'});
  assert.equal(await link.getAttribute('href'), issue.url);
  assert.equal(await link.getAttribute('rel'), 'noopener noreferrer');
  await page.keyboard.press('Escape'); assert.equal(await page.evaluate(() => document.activeElement.id), 'issue-a');
  await page.locator('#search').fill('complete details'); assert.equal(await page.locator('#map .card').count(), 1);
  await page.locator('#search').fill('nothing-matches'); assert.match(await page.locator('#map').innerText(), /No issues match your search/);
  await page.locator('#search').fill('');
  for (const url of ['javascript:alert(1)', 'http://linear.app/a', 'https://linear.app.evil.test/a', 'https://evil.test/a', 'https://user:pass@linear.app/a']) {
    snapshot.nodes[0].issue.url = url; await page.locator('#refresh').click(); await ready(page);
    await page.evaluate(() => window.ldm.selectIssue('a'));
    assert.equal(await page.getByRole('link', {name: 'Open in Linear'}).count(), 0, url);
  }
});

test('direct blockers/unblocks navigate external and unavailable nodes without claiming completeness', async t => {
  const page = await open(t, 'external-unreadable'); await ready(page);
  await page.locator('#issue-a').click();
  const buttons = page.locator('#details .relations button');
  assert.equal(await buttons.count(), 3);
  await page.locator('#details').getByRole('button', {name: /Unavailable issue Known endpoint/}).click();
  assert.match(await page.locator('#detail-content').innerText(), /Unavailable endpoint \(unreadable\)/);
  assert.match(await page.locator('#detail-content').innerText(), /does not confirm there are none/);
  assert.equal(await page.getByRole('link', {name: 'Open in Linear'}).count(), 0);
  await page.locator('#details').getByRole('button', {name: /OAUTH-a Demonstration issue a/}).click();
  await page.locator('#details').getByRole('button', {name: /OAUTH-ncoming Demonstration issue incoming/}).click();
  assert.match(await page.locator('#detail-content').innerText(), /External context/);
  assert.match(await page.locator('#detail-content').innerText(), /own dependencies have not been fully loaded/);
  assert.match(await page.locator('#detail-content').innerText(), /Foundation/);
});

test('shell operates without optional demo route and C2 hooks publish independent snapshots', async t => {
  const page = await open(t, 'reference', async page => { await page.route('**/api/v1/demo', route => reply(route, apiError, 404)); });
  await ready(page); assert.equal(await page.locator('#map .card').count(), 26);
  assert.equal(await page.locator('#map svg').count(), 0);
  const result = await page.evaluate(() => {
    let calls = 0; const unsub = window.ldm.subscribe(s => { calls++; s.teams.length = 0; });
    window.ldm.setSearch('Token ep'); window.ldm.selectIssue('i16', {focusDetails: false});
    unsub(); window.ldm.setSearch('');
    const state = window.ldm.getState(); state.snapshot.nodes.length = 0;
    return {calls, teams: window.ldm.getState().teams.length, nodes: window.ldm.getState().snapshot.nodes.length, pinned: window.ldm.getState().pinnedIssueId};
  });
  assert.equal(result.calls, 3); assert.equal(result.nodes, 26); assert.ok(result.teams > 0); assert.equal(result.pinned, 'i16');
  await page.setViewportSize({width: 390, height: 844});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
});
