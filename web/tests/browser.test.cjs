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
const ready = page => waitState(page, () => window.ldm?.getState().phase === 'ready' && document.getElementById('map').dataset.layoutState !== 'loading');
const ids = page => page.evaluate(() => window.ldm.getState().snapshot?.nodes.filter(n => n.scope === 'primary').map(n => n.id));
const expandFilters = async page => { if (await page.locator('#scope-fields').isHidden()) await page.locator('#scope-toggle').click(); };
const choose = async (page, id, value) => { await expandFilters(page); await page.locator(`#${id}`).selectOption(value); };
const apply = async page => { if (await page.locator('#load').isEnabled()) await page.locator('#load').click(); };
const check = async (page, label) => { await expandFilters(page); await page.getByLabel(label, {exact: true}).check(); await apply(page); };
const uncheck = async (page, label) => { await expandFilters(page); await page.getByLabel(label, {exact: true}).uncheck(); await apply(page); };
const waitPrimary = (page, expected) => page.waitForFunction(ids => {
  const s = window.ldm.getState();
  return s.phase === 'ready' && document.getElementById('map').dataset.layoutState !== 'loading' && JSON.stringify(s.snapshot?.nodes.filter(n => n.scope === 'primary').map(n => n.id)) === JSON.stringify(ids);
}, expected);

// These use F0's real embedded Go API, not a frontend reimplementation of scope.
test('All, multiple milestones, No milestone, empty explicit selection and keyboard controls', async t => {
  const page = await open(t);
  await ready(page); assert.deepEqual(await ids(page), ['a', 'b', 'n']);
  await page.evaluate(() => document.activeElement.blur());
  await page.locator('.skip-link').focus();
  assert.equal(await page.evaluate(() => document.activeElement.className), 'skip-link');
  assert.equal(await page.locator('.skip-link').evaluate(link => getComputedStyle(link).clipPath), 'none');
  await page.keyboard.press('Tab');
  assert.equal(await page.evaluate(() => document.activeElement.id), 'scope-toggle');
  await expandFilters(page);
  await page.getByLabel('All (*)', {exact: true}).focus();
  await page.keyboard.press('Space'); await ready(page);
  assert.equal(await page.locator('#map .card').count(), 3, 'Draft changes keep the displayed snapshot until Load');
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
  await choose(page, 'team', 'team-b'); await ready(page);
  assert.equal(await page.locator('#project').inputValue(), '');
  assert.equal(await page.getByLabel('All (*)', {exact: true}).isDisabled(), true);
  assert.equal(await page.locator('#map .card').count(), 0);
  await choose(page, 'project', 'project-a'); await ready(page);
  assert.equal(await page.getByLabel('All (*)', {exact: true}).isChecked(), false);
  await check(page, 'All (*)'); await waitPrimary(page, ['b', 'c']);
  await choose(page, 'team', 'team-a'); await ready(page);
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
  await choose(page, 'team', 'team-a'); await ready(page);
  await choose(page, 'project', 'project-a'); await ready(page);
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
  await choose(page, 'team', 'team-b'); await ready(page);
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
      assert.match(await page.locator('#refresh').getAttribute('title'), /none yet/);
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
  const timestamp = await page.locator('#refresh').getAttribute('title');
  await page.route('**/api/v1/map', route => reply(route, apiError, 503));
  await page.locator('#refresh').click(); await waitState(page, () => window.ldm.getState().phase === 'error');
  assert.deepEqual(await ids(page), ['a', 'b', 'n']);
  assert.equal(await page.locator('#refresh').getAttribute('title'), timestamp);
  assert.match(await page.locator('#warnings').innerText(), /Stale data/);
  await page.unroute('**/api/v1/map'); await page.locator('#retry').click(); await ready(page);
  assert.equal(await page.locator('#warnings').innerText(), '');
  assert.match(await page.locator('#status').innerText(), /Refresh finished/);
});

test('late map response cannot replace a newer selection even if abort is ignored', async t => {
  let release;
  const page = await open(t, 'no-milestone', async page => {
    await page.addInitScript(() => { const original = window.fetch; window.fetch = (url, options = {}) => original(url, String(url).includes('/map') ? {...options, signal: undefined} : options); });
  });
  await ready(page);
  const f = fixtureData('no-milestone');
  await page.route('**/api/v1/map', async route => {
    if (route.request().postDataJSON().selection.milestones.mode === 'all') {
      await new Promise(resolve => { release = resolve; }); await reply(route, f.cases[0].expected);
    } else await route.continue();
  });
  await page.locator('#refresh').click();
  await page.waitForFunction(() => window.ldm.getState().pending === 'map');
  await check(page, 'Foundation'); await waitPrimary(page, ['a']);
  const late = page.waitForResponse(response => response.url().endsWith('/map') && response.request().postDataJSON().selection.milestones.mode === 'all');
  release(); await late; await page.waitForLoadState('networkidle');
  assert.deepEqual(await ids(page), ['a']);
  assert.equal(await page.getByLabel('Foundation', {exact: true}).isChecked(), true);
});

test('late project/milestone responses cannot repopulate controls for another parent', async t => {
  const page = await open(t, 'no-milestone', async page => {
    await page.addInitScript(() => { const fetch = window.fetch; window.aborts = 0; window.fetch = (url, options = {}) => { options.signal?.addEventListener('abort', () => window.aborts++); return fetch(url, {...options, signal: undefined}); }; });
  });
  await ready(page);
  let releaseProjects, releaseMilestones;
  await page.route('**/api/v1/projects?teamId=team-b', async route => { await new Promise(resolve => { releaseProjects = resolve; }); await route.continue(); });
  await choose(page, 'team', 'team-b');
  await choose(page, 'team', 'team-a'); await ready(page);
  const lateProjects = page.waitForResponse('**/api/v1/projects?teamId=team-b');
  releaseProjects(); await lateProjects; await page.waitForLoadState('networkidle');
  assert.deepEqual(await page.locator('#project option').evaluateAll(options => options.map(o => o.value)), ['', 'project-a']);
  await page.route('**/api/v1/milestones?projectId=project-a', async route => { await new Promise(resolve => { releaseMilestones = resolve; }); await route.continue(); });
  await choose(page, 'project', 'project-a');
  await choose(page, 'team', ''); await ready(page);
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

test('mismatched response selection produces an actionable error without replacing the map', async t => {
  const page = await open(t); await ready(page);
  await page.route('**/api/v1/map', route => reply(route, fixtureData('no-milestone').cases[1].expected));
  await page.locator('#refresh').click(); await waitState(page, () => window.ldm.getState().phase === 'error');
  assert.match(await page.locator('#status').innerText(), /different scope/);
  assert.deepEqual(await ids(page), ['a', 'b', 'n']);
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
  const titleHeight = await page.locator('#issue-a .title').evaluate(el => el.clientHeight);
  assert.ok(titleHeight >= 50, 'Long titles get three lines on the map');
  await page.locator('#search').fill('oauth-A');
  assert.equal(await page.locator('#map .search-match').count(), 1);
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
  await page.locator('#search').fill('complete details'); assert.equal(await page.locator('#map .search-match').count(), 1);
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
  await page.locator('#show-context').check(); await laidOut(page);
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
  assert.equal(await page.locator('#map .graph > svg').count(), 1);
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

const laidOut = page => page.waitForFunction(() => document.getElementById('map').dataset.layoutState === 'ready', null, {timeout: 30000});
const visibleInMap = (page, id) => page.evaluate(id => {
  const card = document.getElementById(`issue-${id}`).getBoundingClientRect(), map = document.getElementById('map').getBoundingClientRect();
  return card.left >= map.left && card.right <= map.right && card.top >= map.top && card.bottom <= map.bottom;
}, id);
const waitVisibleInMap = (page, id) => page.waitForFunction(id => {
  const card = document.getElementById(`issue-${id}`).getBoundingClientRect(), map = document.getElementById('map').getBoundingClientRect();
  return card.left >= map.left && card.right <= map.right && card.top >= map.top && card.bottom <= map.bottom;
}, id);

test('automatic reference layout preserves arrows, text and selected relationships', async t => {
  const page = await open(t, 'reference'); await laidOut(page);
  const f = fixtureData('reference').cases[0].expected;
  assert.equal(await page.locator('#map .card').count(), f.nodes.length);
  assert.equal(await page.locator('#map .edge').count(), f.edges.length);
  const geometry = await page.locator('.edge').evaluateAll(paths => paths.map(path => {
    const a = path.getPointAtLength(0), b = path.getPointAtLength(path.getTotalLength());
    return {source: path.dataset.source, target: path.dataset.target, topDown: b.y > a.y,
      marker: path.getAttribute('marker-end'), curved: path.getAttribute('d').includes('Q'), dashed: getComputedStyle(path).strokeDasharray};
  }));
  assert.deepEqual(geometry.map(e => `${e.source}->${e.target}`).sort(), f.edges.map(e => e.id).sort());
  assert.ok(geometry.every(e => e.topDown && e.marker));
  for (const edge of geometry) assert.equal(edge.dashed, f.nodes.find(n => n.id === edge.source).issue.state.type === 'completed' ? '5px, 5px' : 'none');
  assert.ok(geometry.some(e => e.curved));
  await page.locator('#issue-i14').focus();
  assert.equal(await visibleInMap(page, 'i14'), true);
  const outgoing = f.edges.filter(e => e.source === 'i14');
  const neighbours = new Set(['i14', ...outgoing.map(e => e.target)]);
  const checkHighlights = async () => {
    assert.equal(await page.locator('.edge[data-highlight=incoming]').count(), 0, 'Completed prerequisites are satisfied');
    assert.equal(await page.locator('.edge[data-highlight=outgoing]').count(), 0, 'Selected completed issue has satisfied outgoing links');
    const visibleLinks = await page.locator('.edge[data-source=i14]').evaluateAll(edges => edges
      .filter(e => e.dataset.highlight === 'satisfied' && getComputedStyle(e).opacity === '1')
      .map(e => e.dataset.edgeId).sort());
    assert.deepEqual(visibleLinks, outgoing.map(e => e.id).sort(), 'Every direct dependent stays visibly connected to the completed selection');
    assert.equal(await page.locator('.edge[data-source=i3][data-target=i16]').evaluate(el => getComputedStyle(el).opacity), '0.14', 'Unrelated completed links stay dimmed');
    assert.equal(await page.locator('.card:not(.focus-dimmed)').count(), neighbours.size);
  };
  assert.equal(await page.locator('.edge[data-highlight=incoming]').count(), 0, 'Focus alone does not select');
  await page.keyboard.press('Enter');
  assert.equal(await page.locator('#issue-i14').getAttribute('aria-pressed'), 'true');
  await page.mouse.move(0, 0); await checkHighlights();
  if (process.env.LDM_SCREENSHOTS) await page.locator('#workspace').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, 'reference-pinned.png')});
  await page.keyboard.press('Escape');
  assert.equal(await page.locator('#issue-i14').getAttribute('aria-pressed'), 'false');
  assert.equal(await page.evaluate(() => document.activeElement.id), 'issue-i14');
  await page.locator('#search').focus();
  await page.locator('#issue-i14').hover();
  assert.equal(await page.locator('.edge[data-highlight=incoming], .focus-dimmed').count(), 0);
  await page.mouse.move(0, 0);
  assert.equal(await page.locator('.card.dimmed').count(), 0);
  await page.locator('#fit-map').click();
  if (process.env.LDM_SCREENSHOTS) await page.locator('.map-section').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, 'reference.png')});
});

test('selection stays anchored while keyboard focus and pointer move elsewhere', async t => {
  const page = await open(t, 'reference'); await laidOut(page);
  await page.locator('#issue-i14').focus(); await page.keyboard.press('Enter');
  const incoming = ['i3', 'i5', 'i6', 'i8', 'i9'];
  const assertAnchored = async () => assert.deepEqual(
    await page.locator('.card[data-relation=satisfied]').evaluateAll(cards => cards.map(c => c.dataset.issueId).sort()), incoming);
  await page.locator('#issue-i16').hover(); await assertAnchored();
  await page.locator('#issue-i1').focus(); await assertAnchored();
  assert.equal(await page.locator('#issue-i1').evaluate(el => getComputedStyle(el).opacity), '1', 'Keyboard focus lifts dimming');
  assert.equal(await page.locator('#issue-i1').evaluate(el => getComputedStyle(el).outlineStyle), 'dashed');
  await page.keyboard.press('Space');
  assert.equal(await page.locator('#issue-i1').getAttribute('aria-pressed'), 'true');
  await page.keyboard.press('Escape');
  assert.equal(await page.locator('.focus-dimmed, .edge[data-highlight=incoming], .edge[data-highlight=outgoing]').count(), 0);
  await page.locator('#issue-i1').hover();
  assert.equal(await page.locator('.focus-dimmed').count(), 0, 'Residual pointer/focus cannot restore dimming');
});

test('real mouse click after Fit keeps the card stationary until activation; Tab still reveals cards', async t => {
  const page = await open(t, 'reference'); await laidOut(page);
  await page.locator('#fit-map').click();
  await page.locator('#map').scrollIntoViewIfNeeded();
  assert.ok(Number(await page.locator('#map').getAttribute('data-zoom')) < .7);
  const card = await page.locator('#issue-i5').boundingBox(), map = await page.locator('#map').boundingBox();
  assert.ok(Math.abs(card.x + card.width / 2 - map.x - map.width / 2) > 100, 'Choose a card far from the viewport centre');
  const transform = await page.locator('.graph').getAttribute('style');
  await page.mouse.move(card.x + card.width / 2, card.y + card.height / 2);
  await page.mouse.down();
  const pressedTransform = await page.locator('.graph').getAttribute('style');
  await page.mouse.up();
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'i5', 'The original mouse target activates on release');
  assert.equal(pressedTransform, transform, 'Pointer-induced focus does not move the graph before mouseup');
  assert.equal(await page.locator('.graph').getAttribute('style'), transform, 'Activation does not pan or zoom');
  assert.equal(await page.locator('.card.dimmed').count(), 0);
  assert.equal(await page.locator('#details').isVisible(), true);
  await page.keyboard.press('Escape');
  await page.locator('#fit-map').click();
  await page.locator('#map').focus();
  await page.keyboard.press('Tab');
  assert.equal(await page.evaluate(() => document.activeElement.id), 'issue-i1');
  assert.ok(Number(await page.locator('#map').getAttribute('data-zoom')) >= .9);
  await waitVisibleInMap(page, 'i1');
  await page.keyboard.press('Enter');
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'i1');
});

test('real mouse click on a partially clipped card does not pan or scroll before activation', async t => {
  const page = await open(t, 'reference'); await laidOut(page);
  await page.locator('#issue-i14').focus();
  await page.locator('#map').scrollIntoViewIfNeeded();
  const map = await page.locator('#map').boundingBox(), card = await page.locator('#issue-i14').boundingBox();
  const shift = map.x + map.width - 4 - (card.x + card.width / 2);
  await page.mouse.move(map.x + 8, map.y + 8); await page.mouse.down();
  await page.mouse.move(map.x + 8 + shift, map.y + 8); await page.mouse.up();
  const clipped = await page.locator('#issue-i14').boundingBox();
  assert.ok(clipped.x < map.x + map.width && clipped.x + clipped.width > map.x + map.width);
  const transform = await page.locator('.graph').getAttribute('style');
  await page.mouse.move((clipped.x + map.x + map.width - 2) / 2, clipped.y + clipped.height / 2);
  await page.mouse.down();
  const pressedTransform = await page.locator('.graph').getAttribute('style');
  const scroll = await page.locator('#map').evaluate(map => [map.scrollLeft, map.scrollTop]);
  await page.mouse.up();
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'i14');
  assert.equal(pressedTransform, transform);
  assert.deepEqual(scroll, [0, 0], 'Pointer focus does not scroll the clipped viewport');
  assert.equal(await page.locator('#details').isVisible(), true);
});

test('cycles and self loops stay visible, labelled and directed to their original endpoints', async t => {
  const page = await open(t, 'cycles'); await laidOut(page);
  const f = fixtureData('cycles').cases[0].expected;
  assert.equal(await page.locator('#map .card').count(), 4);
  assert.equal(await page.locator('.card.in-cycle').count(), 3);
  assert.match(await page.locator('#cycle-summary').innerText(), /2 dependency cycles/);
  for (const edge of f.edges) {
    const result = await page.locator('.edge').evaluateAll((paths, edge) => {
      const p = paths.find(p => p.dataset.edgeId === edge.id);
      const ends = [p.getPointAtLength(0), p.getPointAtLength(p.getTotalLength())];
      const cards = [edge.source, edge.target].map(id => document.getElementById(`issue-${id}`));
      const atBoundary = ends.map((point, i) => {
        const c = cards[i], x = parseFloat(c.style.left), y = parseFloat(c.style.top), w = parseFloat(c.style.width), h = parseFloat(c.style.height);
        const within = point.x >= x - .1 && point.x <= x + w + .1 && point.y >= y - .1 && point.y <= y + h + .1;
        return within && Math.min(Math.abs(point.x-x),Math.abs(point.x-x-w),Math.abs(point.y-y),Math.abs(point.y-y-h)) < .1;
      });
      return {atBoundary, length: p.getTotalLength(), marker: p.getAttribute('marker-end'), d: p.getAttribute('d')};
    }, edge);
    assert.deepEqual(result.atBoundary, [true, true], edge.id);
    assert.ok(result.length > 20, edge.id);
    assert.ok(result.marker); assert.equal(result.d.includes('NaN'), false);
  }
  if (process.env.LDM_SCREENSHOTS) await page.locator('.map-section').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, 'cycles.png')});
});

test('longest-chain controls, analysis and warnings are absent', async t => {
  for (const name of ['tied-chains', 'partial', 'empty', 'cycles']) {
    const page = await open(t, name); await ready(page);
    assert.equal(await page.locator('#chain-toggle, #chain-reason, .chain-key').count(), 0);
    assert.doesNotMatch(await page.locator('body').innerText(), /longest.*chain/i);
    assert.equal(await page.evaluate(() => Object.hasOwn(window.ldm.getState().snapshot, 'longestChain')), false);
    if (name === 'partial') assert.match(await page.locator('#warnings').innerText(), /Partial data/);
  }
});

test('isolated issues, authoritative colours, dependency fields and context labels survive layout', async t => {
  const isolated = await open(t, 'isolated'); await laidOut(isolated);
  assert.equal(await isolated.locator('.card').count(), 2);
  await isolated.locator('#show-canceled').check(); await laidOut(isolated);
  assert.equal(await isolated.locator('.card').count(), 3); assert.equal(await isolated.locator('.edge').count(), 0);
  const states = await open(t, 'workflow-states'); await laidOut(states);
  await states.locator('#show-canceled').check(); await laidOut(states);
  const f = fixtureData('workflow-states').cases[0].expected;
  for (const node of f.nodes) {
    assert.ok((await states.locator(`#issue-${node.id}`).getAttribute('class')).split(' ').includes(node.displayStatus));
    if (['in_progress','review'].includes(node.displayStatus) && node.readiness.blockerIds.length) {
      assert.match(await states.locator(`#issue-${node.id} .card-dependencies`).innerText(), /Blocked · 1/);
    }
  }
  // Review mapping preserves the raw name while showing dependency evidence.
  const modified = clone(f);
  modified.nodes[0].issue.state = {id:'custom-review',name:'Final quality gate',type:'started'};
  modified.nodes[0].displayStatus = 'review';
  modified.nodes[0].readiness = {status:'blocked',blockerIds:['d'],attentionIds:[],reasons:[]};
  await states.route('**/api/v1/map', route => reply(route, modified));
  await states.locator('#refresh').click(); await ready(states);
  assert.ok((await states.locator(`#issue-${modified.nodes[0].id}`).getAttribute('class')).includes('review'));
  assert.match(await states.locator(`#issue-${modified.nodes[0].id} .card-dependencies`).innerText(), /Blocked · 1/);
  assert.match(await states.locator(`#issue-${modified.nodes[0].id} .card-workflow`).innerText(), /Final quality gate/);
  const external = await open(t, 'external-unreadable'); await laidOut(external);
  await external.locator('#show-context').check(); await laidOut(external);
  assert.equal(await external.locator('.card.context').count(), 3);
  assert.match(await external.locator('#map').innerText(), /External context/);
  assert.match(await external.locator('#map').innerText(), /Unavailable/);
  if (process.env.LDM_SCREENSHOTS) await external.locator('.map-section').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, 'external.png')});
});

function gridSnapshot(count) {
  const snapshot = clone(fixtureData('isolated').cases[0].expected), template = snapshot.nodes[0];
  snapshot.nodes = Array.from({length: count}, (_, i) => {
    const node = clone(template);
    node.id = node.issue.id = `grid-${String(i).padStart(3, '0')}`;
    node.issue.identifier = `GRID-${i + 1}`; node.issue.title = `Card ${i + 1} in a compact dependency map`;
    node.issue.milestoneId = i % 2 ? 'm1' : 'm2';
    if (i % 3 === 0) { node.displayStatus = 'done'; node.issue.state = {id:'completed',name:'Done',type:'completed'}; }
    return node;
  });
  snapshot.edges = []; snapshot.cycles = [];
  snapshot.counts = {primary: count, context: 0, unavailable: 0};
  return snapshot;
}
const allCardsVisible = page => page.locator('#map').evaluate(map => {
  const bounds = map.getBoundingClientRect();
  return [...map.querySelectorAll('.card')].every(card => {
    const box = card.getBoundingClientRect();
    return box.left >= bounds.left && box.top >= bounds.top && box.right <= bounds.right && box.bottom <= bounds.bottom;
  });
});

test('unrelated cards fit at 100%, use rows and columns, and move completed cards toward the top on refresh', async t => {
  const snapshot = gridSnapshot(12);
  const page = await open(t, 'isolated', page => page.route('**/api/v1/map', route => reply(route, snapshot)));
  await laidOut(page);
  assert.equal(Number(await page.locator('#map').getAttribute('data-zoom')), 1);
  assert.equal(await allCardsVisible(page), true);
  const positions = await page.locator('.card').evaluateAll(cards => cards.map(c => ({x:c.style.left,y:c.style.top,done:c.classList.contains('done')})));
  assert.ok(new Set(positions.map(p => p.x)).size > 1);
  assert.ok(new Set(positions.map(p => p.y)).size > 1);
  assert.ok(Math.max(...positions.filter(p => p.done).map(p => parseFloat(p.y))) <= Math.min(...positions.filter(p => !p.done).map(p => parseFloat(p.y))));
  if (process.env.LDM_SCREENSHOTS) await page.locator('.map-section').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, 'compact-grid.png')});
  const id = snapshot.nodes.at(-1).id, before = await page.locator(`#issue-${id}`).evaluate(c => parseFloat(c.style.top));
  snapshot.nodes.at(-1).displayStatus = 'done';
  snapshot.nodes.at(-1).issue.state = {id:'completed',name:'Done',type:'completed'};
  await page.locator('#refresh').click(); await laidOut(page); await ready(page);
  assert.ok(await page.locator(`#issue-${id}`).evaluate(c => parseFloat(c.style.top)) < before);
  assert.equal(await allCardsVisible(page), true);
});

for (const fitControl of ['button', 'Home']) test(`sparse 176-card map fits after resize with active search using ${fitControl} and retains the pin`, async t => {
  const snapshot = gridSnapshot(176);
  for (let i = 0; i < 72; i += 4) for (let j = 0; j < 3; j++) {
    const source = snapshot.nodes[i+j].id, target = snapshot.nodes[i+j+1].id;
    snapshot.edges.push({id:`${source}->${target}`,source,target,relationIds:[]});
  }
  const page = await open(t, 'isolated', page => page.route('**/api/v1/map', route => reply(route, snapshot)));
  await laidOut(page);
  assert.equal(await page.locator('.card').count(), 176); assert.equal(await page.locator('.edge').count(), 54);
  assert.ok(Number(await page.locator('#map').getAttribute('data-zoom')) > .25);
  assert.equal(await allCardsVisible(page), true, 'Initial fitting must not clamp zoom and clip the map');
  if (process.env.LDM_SCREENSHOTS) await page.locator('.map-section').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, 'compact-sparse.png')});
  const width = await page.locator('.graph').evaluate(graph => parseFloat(graph.style.width));
  await page.evaluate(() => window.ldm.selectIssue('grid-175', {focusDetails:false}));
  await page.locator('#search').fill('GRID-1');
  assert.ok(Number(await page.locator('#map').getAttribute('data-zoom')) >= .9);
  await page.setViewportSize({width: 1000, height: 1200});
  await page.waitForFunction(() => document.getElementById('map').clientWidth < 700);
  if (fitControl === 'button') await page.locator('#fit-map').click();
  else { await page.locator('#map').focus(); await page.keyboard.press('Home'); }
  await laidOut(page);
  assert.ok(await page.locator('.graph').evaluate(graph => parseFloat(graph.style.width)) < width);
  assert.equal(await allCardsVisible(page), true);
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'grid-175');
  assert.equal(await page.locator('#search').inputValue(), 'GRID-1');
  assert.ok(await page.locator('.card.search-match').count() > 1);
  // Fit suppresses automatic search centering only for this layout request.
  // Explicit navigation to the next result still restores a readable camera.
  await page.locator('#next-match').click();
  assert.ok(Number(await page.locator('#map').getAttribute('data-zoom')) >= .9);
  const nextMatch = await page.evaluate(() => window.ldm.getState().matchingIds[1]);
  assert.equal(await visibleInMap(page, nextMatch), true);
});

test('pan, anchored zoom, fit, search navigation, refresh and resize retain the pin without relayout', async t => {
  const page = await open(t, 'reference'); await laidOut(page);
  const layoutMs = await page.locator('#map').getAttribute('data-layout-ms');
  await page.locator('#search').fill('oauth-1');
  assert.equal(await page.locator('.card').count(), 26, 'Search does not truncate the graph');
  assert.equal(await visibleInMap(page, 'i1'), true);
  await page.locator('#next-match').click(); assert.match(await page.locator('#match-position').innerText(), /Result 2 of/);
  await page.locator('#previous-match').click(); assert.match(await page.locator('#match-position').innerText(), /Result 1 of/);
  await page.locator('#search').press('Enter'); assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'i1');
  await page.locator('#search').fill('no-match'); assert.equal(await page.locator('#issue-i1').getAttribute('aria-pressed'), 'true');
  await page.locator('#search').fill('');
  await page.locator('#fit-map').click();
  const fitZoom = Number(await page.locator('#map').getAttribute('data-zoom'));
  await page.locator('#zoom-in').click(); assert.ok(Number(await page.locator('#map').getAttribute('data-zoom')) > fitZoom);
  await page.locator('#zoom-out').click(); assert.ok(Math.abs(Number(await page.locator('#map').getAttribute('data-zoom')) - fitZoom) < .001);
  await page.locator('#map').focus();
  const before = await page.locator('.graph').getAttribute('style');
  await page.keyboard.press('ArrowRight'); assert.notEqual(await page.locator('.graph').getAttribute('style'), before);
  const box = await page.locator('#map').boundingBox();
  await page.mouse.move(box.x + 8, box.y + 8); await page.mouse.down();
  await page.mouse.move(box.x + 60, box.y + 45); await page.mouse.up();
  const dragged = await page.locator('.graph').getAttribute('style'); assert.notEqual(dragged, before);
  await page.mouse.wheel(0, -120); await page.waitForFunction(z => Number(document.getElementById('map').dataset.zoom) > z, fitZoom);
  await page.setViewportSize({width: 1000, height: 900});
  await page.waitForFunction(() => document.getElementById('map').clientWidth < 700);
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'i1');
  const resizedZoom = await page.locator('#map').getAttribute('data-zoom');
  await page.locator('#map').evaluate(map => { map.style.height = '450px'; });
  await page.waitForFunction(() => document.getElementById('map').clientHeight === 448);
  assert.equal(await page.locator('#map').getAttribute('data-zoom'), resizedZoom, 'Resize does not change zoom to refocus the selected issue');
  await page.locator('#refresh').click(); await ready(page);
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'i1');
  assert.equal(await page.locator('#map').getAttribute('data-layout-ms'), layoutMs);
  await page.setViewportSize({width: 390, height: 844});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await page.keyboard.press('Escape'); assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), null);
});

// Hold a completed response, deliberately deliver it after terminate(), and prove
// that a generation guard protects cancellation and changes of scope.
async function holdFirstLayout(page) {
  await page.addInitScript(() => {
    const NativeWorker = window.Worker;
    let first = true;
    window.Worker = class {
      constructor(url) {
        const hold = first; first = false;
        this.worker = new NativeWorker(url);
        this.worker.onmessage = event => {
          if (hold && event.data.result) window.deliverOldLayout = () => this.onmessage?.(event);
          else this.onmessage?.(event);
        };
        this.worker.onerror = event => this.onerror?.(event);
      }
      postMessage(message) { this.worker.postMessage(message); }
      terminate() { this.worker.terminate(); }
    };
  });
}
test('cancellation remains usable and late layout responses cannot revive cancelled or superseded maps', async t => {
  for (const changeScope of [false, true]) {
    const page = await open(t, 'no-milestone', holdFirstLayout);
    await page.waitForFunction(() => Boolean(window.deliverOldLayout));
    assert.equal(await page.locator('#cancel-layout').isVisible(), true);
    if (changeScope) {
      await check(page, 'Foundation'); await laidOut(page);
      assert.equal(await page.locator('.card').count(), 1);
    } else {
      await page.locator('#cancel-layout').click();
      assert.equal(await page.locator('#map').getAttribute('aria-busy'), 'false');
      assert.match(await page.locator('#layout-status').innerText(), /cancelled/);
    }
    await page.evaluate(() => window.deliverOldLayout());
    assert.equal(await page.locator('.card').count(), changeScope ? 1 : 0);
    if (!changeScope) { await page.locator('#retry-layout').click(); await laidOut(page); assert.equal(await page.locator('.card').count(), 3); }
  }
});

test('browser assets and worker load entirely from the Go origin; bundle hash is pinned', async t => {
  const requests = [];
  const page = await open(t, 'reference', async page => page.context().on('request', request => requests.push(request.url())));
  await laidOut(page);
  const origin = new URL(page.url()).origin;
  assert.ok(requests.every(url => url.startsWith(`${origin}/`)), requests.join('\n'));
  for (const asset of ['/snapshot.js', '/graph.js', '/graph.css', '/layout-worker.js', '/vendor/dagre-1.1.8.min.js', '/vendor/dagre-LICENSE', '/vendor/graphlib-LICENSE']) {
    const response = await page.request.get(`${origin}${asset}`); assert.equal(response.status(), 200, asset);
    if (asset.endsWith('.min.js')) assert.equal(require('node:crypto').createHash('sha256').update(await response.body()).digest('hex'), 'c35b8d6f410ce7bdd302fc00cad27331184e52b2e738609e55ae3bbb4fb4849f');
  }
});

test('500 selected issues and 2000 edges: record cold layout and data-to-paint timings without truncation', async t => {
  const runs = [];
  const page = await open(t, 'large');
  for (let i = 0; i < 5; i++) {
    if (i) await page.reload();
    await laidOut(page);
    assert.equal(await page.locator('.card').count(), 500); assert.equal(await page.locator('.edge').count(), 2000);
    runs.push(await page.locator('#map').evaluate(map => ({layoutMs: Number(map.dataset.layoutMs), readyMs: Number(map.dataset.readyMs)})));
  }
  const result = {browser: browser.version(), viewport: '1440x1100', headless: true, nodes: 500, edges: 2000,
    timing: 'Worker layout and snapshot-to-first-paint opportunity (includes startup, transfer and DOM)', runs,
    targetMet: runs.every(run => run.readyMs < 2000)};
  t.diagnostic(JSON.stringify(result));
  if (process.env.LDM_PERFORMANCE_FILE) require('node:fs').writeFileSync(process.env.LDM_PERFORMANCE_FILE, JSON.stringify(result, null, 2));
  // Performance is recorded honestly, not made a flaky cross-machine assertion.
  assert.ok(runs.every(run => Number.isFinite(run.layoutMs) && Number.isFinite(run.readyMs)));
  await page.locator('#search').fill('PERF-500'); await page.locator('#search').press('Enter');
  assert.equal(await visibleInMap(page, 'perf-499'), true);
  if (process.env.LDM_SCREENSHOTS) await page.locator('.map-section').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, 'large-focused.png')});
});

test('Load applies a finished selection, uses cached milestones and collapses filters beside permanent details', async t => {
  let requests = 0;
  const page = await open(t, 'no-milestone', async page => {
    page.on('request', request => { if (request.url().endsWith('/map')) requests++; });
  });
  await ready(page);
  assert.equal(requests, 1);
  assert.equal(await page.locator('#scope-fields').isHidden(), true);
  assert.equal(await page.locator('#details').isVisible(), true);
  const bounds = await page.evaluate(() => {
    const map = document.getElementById('map').getBoundingClientRect(), details = document.getElementById('details').getBoundingClientRect();
    return {mapTop:map.top, detailTop:details.top, height:map.height, width:document.querySelector('main').getBoundingClientRect().width, viewport:innerWidth};
  });
  assert.equal(bounds.mapTop,bounds.detailTop);
  assert.ok(bounds.height > 800); assert.equal(bounds.width,bounds.viewport);
  await expandFilters(page);
  await page.getByLabel('Foundation', {exact:true}).check();
  await page.getByLabel('Delivery', {exact:true}).check();
  assert.equal(requests,1); assert.deepEqual(await ids(page),['a','b','n']);
  await page.locator('#load').click(); await waitPrimary(page,['a','b']);
  assert.equal(requests,1); assert.equal(await page.locator('#scope-fields').isHidden(),true);
  await uncheck(page,'Delivery'); await waitPrimary(page,['a']);
  await check(page,'Delivery'); await waitPrimary(page,['a','b']);
  assert.equal(requests,1,'Previously loaded milestone toggles stay entirely in the browser');
  assert.equal(await page.locator('#milestone-legend').isVisible(),true);
  assert.match(await page.locator('#refresh').getAttribute('title'), /Last complete success/);
  await page.locator('#milestone-key summary').click();
  assert.equal(await page.locator('#milestone-legend').isVisible(),false);
  const colors = await page.locator('.card .milestone-marker').evaluateAll(markers => markers.map(marker => getComputedStyle(marker).backgroundColor));
  assert.equal(new Set(colors).size,2);
  await expandFilters(page); await page.locator('#scope-toggle').click();
  assert.equal(await page.locator('#scope-fields').isHidden(),true);
});

test('projects filter by typed names and group by status; milestones follow Linear order', async t => {
  const page = await open(t,'no-milestone',async page => {
    const meta=fixtureData('no-milestone').cases[0].expected.meta;
    const status = (name,type,position=0) => ({id:name,name,type,position,color:'#58a6ff'});
    await page.route('**/api/v1/projects?*',route => reply(route,{meta,data:[
      {id:'project-a',name:'Authentication launch',teamIds:['team-a'],status:status('In progress','started')},
      {id:'project-b',name:'Billing cleanup',teamIds:['team-a'],status:status('Planned','planned')},
      {id:'project-c',name:'Authentication research',teamIds:['team-a'],status:status('Done','completed')},
    ]}));
    await page.route('**/api/v1/milestones?*',route => reply(route,{meta,data:[
      {id:'m2',name:'Delivery',projectId:'project-a',sortOrder:20},
      {id:'m1',name:'Foundation',projectId:'project-a',sortOrder:-1},
    ]}));
  });
  await ready(page); await expandFilters(page);
  assert.deepEqual(await page.locator('#project optgroup').evaluateAll(groups=>groups.map(g=>g.label)),['In progress','Planned','Done']);
  await page.locator('#project-search').fill('AUTHENTICATION');
  assert.deepEqual(await page.locator('#project option').evaluateAll(options=>options.map(o=>o.value)),['','project-a','project-c']);
  await page.locator('#project-search').fill('does not exist'); assert.equal(await page.locator('#project-empty').isVisible(),true);
  assert.equal(await page.evaluate(()=>window.ldm.getState().projectId),'project-a','Searching does not change the selected project');
  await page.locator('#project-search').fill('');
  assert.deepEqual(await page.locator('#milestone-options input[data-kind=id]').evaluateAll(inputs=>inputs.map(i=>i.dataset.id)),['m1','m2']);
});

test('switching issues resets detail scroll without moving the map', async t => {
  const page = await open(t, 'reference'); await laidOut(page);
  await page.setViewportSize({width:1440,height:700});
  await page.locator('#fit-map').click();
  await page.locator('#issue-i14').click();
  await page.locator('#details').evaluate(panel=>{panel.scrollTop=panel.scrollHeight;});
  const sameIssueScroll = await page.locator('#details').evaluate(panel=>panel.scrollTop);
  await page.locator('#issue-i14').click();
  assert.equal(await page.locator('#details').evaluate(panel=>panel.scrollTop),sameIssueScroll,'Reselecting the same issue keeps its reading position');
  for (const [id, keyboard] of [['i16',false],['i14',true]]) {
    await page.locator('#details').evaluate(panel=>{panel.scrollTop=panel.scrollHeight;});
    assert.ok(await page.locator('#details').evaluate(panel=>panel.scrollTop)>100,'Start with a scrolled detail panel');
    if (keyboard) await page.locator('#issue-'+id).focus();
    const before = await page.locator('.graph').getAttribute('style');
    if (keyboard) await page.keyboard.press('Enter');
    else await page.locator('#issue-'+id).click();
    assert.equal(await page.locator('#details').evaluate(panel=>panel.scrollTop),0);
    assert.equal(await page.locator('.graph').getAttribute('style'),before,'Selection must not move or zoom the map');
    const headingVisible = await page.locator('#detail-title').evaluate(heading=>{
      const h=heading.getBoundingClientRect(),p=document.getElementById('details').getBoundingClientRect();
      return h.top>=p.top && h.bottom<=p.bottom;
    });
    assert.ok(headingVisible,'The new issue title is visible at the top');
  }
});

test('sidebar sections stay in flow and collapsing issue details clears selection', async t => {
  const page = await open(t, 'no-milestone'); await laidOut(page);
  assert.deepEqual(await page.locator('#details > details > summary').allTextContents(), ['Selected issue details','Status colours','Milestones']);
  await page.locator('#issue-a').click();
  const before = await page.locator('.graph').getAttribute('style');
  await page.locator('#issue-details > summary').click();
  await page.waitForFunction(() => window.ldm.getState().pinnedIssueId === null);
  assert.equal(await page.locator('#issue-a').getAttribute('aria-pressed'), 'false');
  assert.equal(await page.locator('#detail-content').isVisible(), false);
  assert.equal(await page.locator('#status-key').isVisible(), true);
  assert.equal(await page.locator('.graph').getAttribute('style'), before);
  assert.equal(await page.evaluate(() => document.activeElement.parentElement.id), 'issue-details');
  await page.locator('#issue-b').focus(); await page.keyboard.press('Enter');
  assert.equal(await page.locator('#detail-title').isVisible(), true);
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'b');
  await page.locator('#status-key > summary').click();
  assert.equal(await page.locator('#status-key .status-legend').isVisible(), false);
  assert.equal(await page.locator('#milestone-legend').isVisible(), true);
  await page.locator('#status-key > summary').click();
  const sections = await page.locator('#details > details').evaluateAll(els => els.map(el => {
    const r = el.getBoundingClientRect(); return {top:r.top,bottom:r.bottom};
  }));
  assert.ok(sections[0].bottom <= sections[1].top && sections[1].bottom <= sections[2].top, 'No section covers another');
});

test('visibility defaults, intersecting filters, search, milestone key and selection follow displayed nodes', async t => {
  const snapshot = clone(fixtureData('no-milestone').cases[0].expected);
  snapshot.nodes.find(n => n.id === 'b').scope = 'context';
  const duplicate = snapshot.nodes.find(n => n.id === 'n');
  duplicate.issue.state.name = 'Duplicate';
  // Exercise a named duplicate even when its type is not Linear's canceled type.
  const canceled = clone(duplicate); canceled.id = canceled.issue.id = 'c'; canceled.issue.identifier = 'OAUTH-c';
  canceled.issue.state = {id:'canceled',name:'Cancelled',type:'canceled'};
  canceled.displayStatus = 'canceled'; canceled.scope = 'context';
  snapshot.nodes.push(canceled);
  snapshot.edges = [{id:'c->a',source:'c',target:'a',relationIds:['ca']}, {id:'a->b',source:'a',target:'b',relationIds:['ab']}];
  snapshot.nodes.find(n => n.id === 'a').readiness = {status:'attention',reasons:['canceled_blocker'],blockerIds:['c']};
  snapshot.nodes.find(n => n.id === 'a').displayStatus = 'attention';
  let requests = 0;
  const page = await open(t, 'no-milestone', async page => {
    await page.route('**/api/v1/map', route => { requests++; return reply(route,snapshot); });
  });
  await laidOut(page);
  const shown = () => page.locator('.card').evaluateAll(cards => cards.map(c => c.dataset.issueId).sort());
  const legend = () => page.locator('#milestone-legend span').allTextContents();
  assert.deepEqual(await shown(), ['a']);
  assert.equal(await page.locator('#show-context').isChecked(), false);
  assert.equal(await page.locator('#show-canceled').isChecked(), false);
  assert.deepEqual(await legend(), ['Foundation']);
  assert.equal(await page.locator('.edge').count(), 0);
  await page.locator('#issue-a').click();
  assert.match(await page.locator('#detail-content').innerText(), /Cancelled prerequisite needs attention/);
  assert.equal(await page.locator('#details .relations button:disabled').count(), 2);
  await page.locator('#show-context').check(); await laidOut(page);
  assert.deepEqual(await shown(), ['a','b']);
  assert.deepEqual(await legend(), ['Foundation','Delivery']);
  assert.equal(await page.locator('.edge').count(), 1);
  await page.locator('#show-canceled').check(); await laidOut(page);
  assert.deepEqual(await shown(), ['a','b','c','n']);
  assert.deepEqual(await legend(), ['Foundation','Delivery','No milestone']);
  assert.equal(await page.locator('.edge').count(), 2);
  await page.locator('#search').fill('OAUTH-c');
  assert.equal(await page.locator('.card.search-match').count(), 1);
  await page.locator('#search').press('Enter');
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), 'c');
  await page.locator('#show-context').uncheck(); await laidOut(page);
  assert.deepEqual(await shown(), ['a','n']);
  assert.deepEqual(await legend(), ['Foundation','No milestone']);
  assert.equal(await page.evaluate(() => window.ldm.getState().pinnedIssueId), null);
  assert.equal(await page.locator('.card.search-match').count(), 0);
  assert.equal(await page.locator('#next-match').isDisabled(), true);
  assert.match(await page.locator('#search-summary').innerText(), /0 search matches in visible issues/);
  assert.equal(await page.evaluate(() => window.ldm.selectIssue('c')), false);
  assert.equal(requests, 1, 'Display filters never fetch new data');
});

test('visibility choices persist independently across reloads and storage failures do not block the map', async t => {
  const page = await open(t, 'workflow-states'); await laidOut(page);
  assert.equal(await page.locator('#issue-b').count(), 0);
  await page.locator('#show-canceled').check(); await laidOut(page);
  await page.reload(); await laidOut(page);
  assert.equal(await page.locator('#show-context').isChecked(), false);
  assert.equal(await page.locator('#show-canceled').isChecked(), true);
  assert.equal(await page.locator('#issue-b').count(), 1);
  await page.locator('#show-context').check();
  await page.locator('#show-canceled').uncheck(); await laidOut(page);
  await page.reload(); await laidOut(page);
  assert.equal(await page.locator('#show-context').isChecked(), true);
  assert.equal(await page.locator('#show-canceled').isChecked(), false);
  await page.locator('#show-context').uncheck();
  await page.reload(); await laidOut(page);
  assert.equal(await page.locator('#show-context').isChecked(), false);
  assert.equal(await page.locator('#show-canceled').isChecked(), false);
  for (const saved of ['{broken', '{"showContext":"true","showCanceled":1}']) {
    await page.evaluate(value => localStorage.setItem('ldm.visibility.v1',value), saved);
    await page.reload(); await laidOut(page);
    assert.equal(await page.locator('#show-context').isChecked(), false);
    assert.equal(await page.locator('#show-canceled').isChecked(), false);
  }
  await page.addInitScript(() => Object.defineProperty(window, 'localStorage', {get() { throw new Error('Storage blocked'); }}));
  await page.reload(); await laidOut(page);
  await page.locator('#show-canceled').check(); await laidOut(page);
  assert.equal(await page.locator('#issue-b').count(), 1);
});

test('an entirely hidden scope explains the display filters and can be restored', async t => {
  const snapshot = clone(fixtureData('no-milestone').cases[0].expected);
  for (const n of snapshot.nodes) { n.issue.state.type = 'canceled'; n.displayStatus = 'canceled'; }
  const page = await open(t, 'no-milestone', async page => {
    await page.route('**/api/v1/map', route => reply(route,snapshot));
  });
  await ready(page);
  assert.equal(await page.locator('.card').count(), 0);
  assert.match(await page.locator('#map').innerText(), /visibility filters/);
  assert.equal(await page.locator('#milestone-legend span').count(), 0);
  await page.locator('#show-canceled').check(); await laidOut(page);
  assert.equal(await page.locator('.card').count(), 3);
});

test('milestone choices fill columns top to bottom before moving right', async t => {
  const f = fixtureData('no-milestone');
  const milestones = Array.from({length:24},(_,i) => ({id:`m${i+1}`,name:`Milestone ${i+1}`,projectId:'project-a',sortOrder:i}));
  const page = await open(t, 'no-milestone', async page => {
    await page.route('**/api/v1/milestones?*', route => reply(route,{meta:f.cases[0].expected.meta,data:milestones}));
  });
  await ready(page); await expandFilters(page);
  for (const width of [2400,1440,390]) {
    await page.setViewportSize({width,height:1100});
    const boxes = await page.locator('#milestone-options label').evaluateAll(els => els.map(el => {
      const r = el.getBoundingClientRect(); return {x:r.x,y:r.y,bottom:r.bottom};
    }));
    const firstColumn = boxes.filter(r => r.x === boxes[0].x);
    assert.ok(firstColumn.length >= 5, 'Fill a full column rather than balancing across the width');
    for (let i=1;i<firstColumn.length;i++) assert.ok(firstColumn[i].y > firstColumn[i-1].bottom);
    assert.ok(boxes[firstColumn.length].x > boxes[0].x);
    assert.equal(boxes[firstColumn.length].y,boxes[0].y);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),true);
  }
});

const cardFields = (page, id) => page.locator(`#issue-${id}`).evaluate(card => ({
  workflow: card.querySelector('.card-workflow').innerText,
  dependencies: card.querySelector('.card-dependencies').innerText,
  label: card.getAttribute('aria-label'),
  stripe: getComputedStyle(card).borderLeftColor,
}));

test('workflow and dependencies remain independent with raw names, explicit fallbacks and accessible descriptions', async t => {
  const page = await open(t, 'workflow-states'); await laidOut(page);
  await page.locator('#show-canceled').check(); await laidOut(page);
  const expected = [
    ['a','Done','Not applicable','rgb(196, 181, 253)'],
    ['b','Cancelled','Not applicable','rgb(179, 191, 206)'],
    ['c','Needs cosmic alignment','Unknown','rgb(179, 191, 206)'],
    ['d','Todo','Needs attention','rgb(240, 217, 118)'],
    ['e','In Progress','Blocked · 1','rgb(131, 184, 255)'],
    ['f','Quality gate','Clear','rgb(131, 184, 255)'],
  ];
  for (const [id, workflow, dependencies, stripe] of expected) {
    const fields = await cardFields(page,id);
    assert.ok(fields.workflow.includes(workflow)); assert.ok(fields.dependencies.includes(dependencies));
    assert.ok(fields.label.includes(`Workflow: ${workflow}`)); assert.ok(fields.label.includes(`Dependencies: ${dependencies}`));
    assert.equal(fields.stripe,stripe);
  }
  assert.match((await cardFields(page,'c')).workflow, /Unknown type · mystery/);
  const contrast = await page.locator('.card').evaluateAll(cards => {
    const luminance = rgb => rgb.map(c => c/255).map(c => c <= .04045 ? c/12.92 : ((c+.055)/1.055)**2.4).reduce((sum,c,i) => sum+c*[.2126,.7152,.0722][i],0);
    // Text starts beyond the narrow tint; test against the neutral card surface.
    const background = luminance([23,31,42]);
    return cards.flatMap(card => [...card.querySelectorAll('strong,.title,.card-field-label,.card-value,.card-note,.card-footer')].map(el => {
      const foreground = luminance(getComputedStyle(el).color.match(/[\d.]+/g).slice(0,3).map(Number));
      return (Math.max(foreground,background)+.05)/(Math.min(foreground,background)+.05);
    }));
  });
  assert.ok(contrast.every(ratio => ratio >= 4.5),'Card text meets normal-text contrast against its surface');
  const icons = await page.locator('.card-workflow .state-icon').evaluateAll(icons => icons.map(icon => icon.innerHTML));
  assert.equal(new Set(icons).size,6,'Completion, cancellation, unknown, queued, progress and review have distinct icons');
  await page.locator('#issue-e').focus();
  assert.equal(await page.locator('#issue-e').evaluate(c => getComputedStyle(c).outlineWidth),'3px');
  await page.keyboard.press('Enter');
  assert.equal(await page.locator('#issue-e').getAttribute('aria-pressed'),'true');
  assert.match(await page.locator('#detail-content').innerText(), /In Progress \(started\)/);
  if (process.env.LDM_SCREENSHOTS) await page.locator('#workspace').screenshot({path:path.join(process.env.LDM_SCREENSHOTS,'workflow-fields.png')});
});

test('clear dependencies use green only for queued work; active and review retain blue alongside attention and blockers', async t => {
  const snapshot = clone(fixtureData('workflow-states').cases[0].expected);
  const add = (id, type, displayStatus, readiness) => {
    const node = clone(snapshot.nodes.find(n => n.id === 'e'));
    node.id = node.issue.id = id; node.issue.identifier = `MIX-${id}`;
    node.issue.state = {id:`state-${id}`,name:type === 'started' ? `Custom ${displayStatus} workflow` : 'Backlog',type};
    node.displayStatus = displayStatus; node.readiness = readiness; snapshot.nodes.push(node);
  };
  const clear = {status:'clear',blockerIds:[],attentionIds:[],reasons:[]};
  const blocked = {status:'blocked',blockerIds:['e'],attentionIds:[],reasons:[]};
  const attention = {status:'attention',blockerIds:['e'],attentionIds:['b','c'],reasons:['canceled_blocker','unknown_blocker','incomplete_data']};
  add('queued-clear','backlog','startable',clear);
  add('queued-blocked','backlog','blocked',blocked);
  add('active-clear','started','in_progress',clear);
  add('review-blocked','started','review',blocked);
  add('active-attention','started','in_progress',attention);
  add('review-attention','started','review',attention);
  add('active-unknown','started','in_progress',{status:'unknown',blockerIds:[],attentionIds:[],reasons:['incomplete_data']});
  // Defensive fallback for a future/unknown workflow with an unrecognised display value.
  add('future','future-type','future-display',{status:'unknown',blockerIds:[],attentionIds:[],reasons:['unknown_state']});
  add('future-ready','future-type','startable',clear);
  add('context-active','started','in_progress',clear);
  snapshot.nodes.at(-1).scope = 'context';
  add('context-done','completed','done',clear);
  snapshot.nodes.at(-1).scope = 'context';
  const page = await open(t,'workflow-states', page => page.route('**/api/v1/map',route => reply(route,snapshot)));
  await laidOut(page);
  assert.equal((await cardFields(page,'queued-clear')).stripe,'rgb(112, 227, 179)');
  assert.equal((await cardFields(page,'queued-clear')).dependencies,'DEPENDENCIES\nClear');
  assert.equal((await cardFields(page,'queued-blocked')).stripe,'rgb(255, 191, 105)');
  assert.equal((await cardFields(page,'queued-blocked')).dependencies,'DEPENDENCIES\nBlocked · 1');
  for (const id of ['active-clear','review-blocked','active-attention','review-attention','active-unknown']) {
    assert.equal((await cardFields(page,id)).stripe,'rgb(131, 184, 255)');
  }
  for (const id of ['active-attention','review-attention']) {
    const fields = await cardFields(page,id);
    assert.match(fields.dependencies,/Blocked · 1 known blocker/);
    assert.match(fields.dependencies,/Needs attention/); assert.match(fields.dependencies,/Incomplete data/);
    assert.match(fields.label,/Blocked · 1 known blocker; Needs attention; Incomplete data/);
  }
  assert.match((await cardFields(page,'active-unknown')).dependencies,/Unknown\nIncomplete data/);
  assert.match((await cardFields(page,'future')).workflow,/Unknown type · future-type/);
  assert.equal((await cardFields(page,'future')).stripe,'rgb(179, 191, 206)');
  assert.equal((await cardFields(page,'future-ready')).stripe,'rgb(179, 191, 206)');
  assert.equal((await cardFields(page,'future-ready')).dependencies,'DEPENDENCIES\nUnknown');
  await page.locator('#show-context').check(); await laidOut(page);
  assert.equal((await cardFields(page,'context-active')).stripe,'rgb(131, 184, 255)');
  assert.equal((await cardFields(page,'context-done')).stripe,'rgb(196, 181, 253)');
  for (const id of ['context-active','context-done']) assert.equal((await cardFields(page,id)).dependencies,'DEPENDENCIES\nNot assessed');
});

test('partial and external evidence retain known blockers and attention when prerequisites are hidden', async t => {
  const partial = await open(t,'partial'); await laidOut(partial);
  assert.match((await cardFields(partial,'a')).dependencies,/Unknown\nIncomplete data/);
  assert.match((await cardFields(partial,'b')).dependencies,/Blocked · 1 known blocker\nIncomplete data/);
  assert.equal(await partial.locator('.card.startable').count(),0);
  const external = await open(t,'external-unreadable'); await laidOut(external);
  const before = await cardFields(external,'a');
  assert.match(before.dependencies,/Blocked · 1 known blocker\nNeeds attention\nIncomplete data/);
  assert.equal(await external.locator('.edge').count(),0);
  await external.locator('#show-context').check(); await laidOut(external);
  assert.deepEqual(await cardFields(external,'a'),before);
  for (const id of ['incoming','outgoing','unreadable']) {
    assert.equal((await cardFields(external,id)).dependencies,'DEPENDENCIES\nNot assessed');
    assert.equal(await external.locator(`#issue-${id}`).evaluate(c => getComputedStyle(c).borderTopStyle),'dashed');
  }
  assert.match((await cardFields(external,'unreadable')).workflow,/Workflow unknown/);
  await external.locator('#issue-a').focus(); await external.keyboard.press('Enter');
  assert.match(await external.locator('#detail-content').innerText(),/Prerequisite is unavailable/);
  assert.match(await external.locator('#detail-content').innerText(),/Dependency evidence is incomplete/);
});

test('measured 284px cards wrap long content without clipping or overlap at reduced zoom and narrow widths', async t => {
  const snapshot = clone(fixtureData('reference').cases[0].expected);
  const long = snapshot.nodes.find(n => n.id === 'i19');
  long.issue.title = 'Carry forward authorisation scopes and safely migrate extraordinarilylongunbrokentokennames into the shared authentication client without losing existing grants';
  long.issue.state.name = 'Implementation awaiting the final quality and security review';
  long.readiness.reasons.push('incomplete_data');
  long.readiness.status = 'attention'; long.readiness.attentionIds = ['i1'];
  const page = await open(t,'reference',page => page.route('**/api/v1/map',route => reply(route,snapshot)));
  await laidOut(page);
  for (const width of [1440,390]) {
    await page.setViewportSize({width,height:1100}); await page.locator('#fit-map').click(); await laidOut(page);
    await page.locator('#search').fill(long.issue.identifier);
    await page.locator('#zoom-out').click(); await page.locator('#zoom-out').click();
    const geometry = await page.locator('.card').evaluateAll(cards => cards.map(card => {
      const box = card.getBoundingClientRect(), css = getComputedStyle(card);
      const inside = [...card.querySelectorAll('span:not(.relationship-label),strong,small,svg')].every(el => {
        const r = el.getBoundingClientRect();
        return r.left >= box.left && r.right <= box.right + .5 && r.top >= box.top && r.bottom <= box.bottom + .5 && el.scrollWidth <= el.clientWidth + 1;
      });
      const flow = card.querySelector('.card-workflow').getBoundingClientRect(), dep = card.querySelector('.card-dependencies').getBoundingClientRect();
      return {id:card.dataset.issueId,x:parseFloat(card.style.left),y:parseFloat(card.style.top),width:parseFloat(css.width),height:parseFloat(css.height),inside,fieldsSeparate:flow.right <= dep.left,stripe:css.borderLeftWidth};
    }));
    for (const card of geometry) {
      assert.equal(card.width,284); assert.equal(card.stripe,'8px');
      assert.equal(card.inside,true,`Content fits ${card.id} at viewport ${width}`); assert.equal(card.fieldsSeparate,true);
      for (const other of geometry) if (card !== other) assert.ok(card.x+card.width<=other.x || other.x+other.width<=card.x || card.y+card.height<=other.y || other.y+other.height<=card.y,`No overlap: ${card.id}/${other.id}`);
    }
    assert.ok(geometry.find(c => c.id === long.id).height > geometry.find(c => c.id === 'i1').height);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),true);
    if (process.env.LDM_SCREENSHOTS) {
      await page.locator('.graph').evaluate(graph => {graph.style.filter='grayscale(1)';});
      await page.locator('.map-section').screenshot({path:path.join(process.env.LDM_SCREENSHOTS,`long-card-gray-${width}.png`)});
      await page.locator('.graph').evaluate(graph => {graph.style.filter='';});
    }
    await page.locator('#search').fill('');
  }
});


test('refresh uses inline accessible icons without adding a feedback row', async t => {
  const page = await open(t); await ready(page);
  let release;
  await page.route('**/api/v1/map', async route => {
    await new Promise(resolve => { release = resolve; });
    await route.continue();
  });
  const mapTop = await page.locator('#map').evaluate(el => el.getBoundingClientRect().top);
  const request = page.waitForRequest('**/api/v1/map');
  await page.locator('#refresh').click();
  await request;
  assert.equal(await page.locator('#status').getAttribute('data-phase'), 'loading');
  assert.equal(await page.locator('#status .state-icon').isVisible(), true);
  assert.match(await page.locator('#status .sr-only').textContent(), /Refreshing issues/);
  assert.match(await page.locator('#status').getAttribute('title'), /Refreshing issues/);
  const inline = await page.locator('#status').evaluate(el => {
    const status = el.getBoundingClientRect(), button = document.getElementById('refresh').getBoundingClientRect();
    return status.left >= button.right && status.top >= button.top && status.bottom <= button.bottom;
  });
  assert.equal(inline, true);
  assert.equal(await page.locator('.feedback').isVisible(), false);
  assert.equal(await page.locator('#map').evaluate(el => el.getBoundingClientRect().top), mapTop);
  release(); await ready(page);
  assert.equal(await page.locator('#status').getAttribute('data-phase'), 'ready');
  assert.equal(await page.locator('#status .state-icon').isVisible(), true);
  assert.match(await page.locator('#status .sr-only').textContent(), /Refresh finished/);
  assert.equal(await page.locator('.feedback').isVisible(), false);
  assert.equal(await page.locator('#map').evaluate(el => el.getBoundingClientRect().top), mapTop);
});

test('sidebar sections restore independent open states across browser reloads', async t => {
  const page = await open(t); await ready(page);
  const sections = ['issue-details', 'status-key', 'milestone-key'];
  const states = () => page.locator('#details > details').evaluateAll(els => els.map(el => el.open));
  assert.deepEqual(await states(), [true, true, true]);
  for (const id of ['status-key', 'milestone-key', 'issue-details', 'status-key', 'milestone-key']) {
    const before = await states(), index = sections.indexOf(id);
    before[index] = !before[index];
    await page.locator(`#${id} > summary`).click();
    await page.waitForFunction(({id, open}) => JSON.parse(localStorage.getItem('ldm.sidebar.v1'))?.[id] === open, {id, open: before[index]});
    await page.reload(); await ready(page);
    assert.deepEqual(await states(), before);
  }
  await page.locator('#issue-a').click();
  assert.equal(await page.locator('#issue-details').getAttribute('open'), '');
});

test('invalid or blocked sidebar storage falls back to usable sections', async t => {
  const page = await open(t); await ready(page);
  for (const saved of ['{broken', 'null', '{"status-key":"false","milestone-key":0}']) {
    await page.evaluate(value => localStorage.setItem('ldm.sidebar.v1', value), saved);
    await page.reload(); await ready(page);
    assert.deepEqual(await page.locator('#details > details').evaluateAll(els => els.map(el => el.open)), [true, true, true]);
  }
  await page.addInitScript(() => Object.defineProperty(window, 'localStorage', {get() { throw new Error('Storage blocked'); }}));
  await page.reload(); await ready(page);
  await page.locator('#status-key > summary').click();
  await page.locator('#milestone-key > summary').click();
  assert.deepEqual(await page.locator('#details > details').evaluateAll(els => els.map(el => el.open)), [true, false, false]);
  await page.locator('#refresh').click(); await ready(page);
  assert.deepEqual(await page.locator('#details > details').evaluateAll(els => els.map(el => el.open)), [true, false, false]);
});

const pin = page => page.evaluate(() => window.ldm.getState().pinnedIssueId);
const background = async page => {
  await page.locator('#map').scrollIntoViewIfNeeded();
  const box = await page.locator('#map').boundingBox();
  return {x: box.x + 4, y: box.y + 4};
};
const clearBackground = async page => { const p = await background(page); await page.mouse.click(p.x, p.y); };

test('Focus view preserves selection, survives clearing/reload, and nested content selects dimmed cards', async t => {
  const page = await open(t); await laidOut(page);
  const toggle = page.getByLabel('Focus view', {exact: true});
  assert.equal(await toggle.isChecked(), true);
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
  await page.locator('#issue-a .card-workflow svg circle').click();
  assert.equal(await pin(page), 'a');
  assert.equal(await page.locator('.card.focus-dimmed').count(), 2);
  assert.equal(await page.locator('#issue-b').evaluate(el => getComputedStyle(el).opacity), '0.26');
  await toggle.uncheck();
  assert.equal(await pin(page), 'a');
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
  assert.equal(await page.locator('#issue-a .relationship-label').innerText(), 'Selected');
  await clearBackground(page);
  assert.equal(await pin(page), null);
  assert.match(await page.locator('#detail-content').innerText(), /Select an issue/);
  assert.equal(await toggle.isChecked(), false);
  await page.locator('#issue-b .card-field-label').first().click();
  assert.equal(await pin(page), 'b');
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
  await toggle.check();
  assert.equal(await pin(page), 'b');
  assert.equal(await page.locator('.card.focus-dimmed').count(), 2);
  await page.locator('#issue-n .title').click();
  assert.equal(await pin(page), 'n', 'A dimmed card is selectable through nested text');
  await clearBackground(page);
  assert.equal(await pin(page), null);
  assert.equal(await toggle.isChecked(), true);
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
  await page.locator('#issue-a').click();
  await page.locator('#issue-details > summary').click();
  await page.waitForFunction(() => window.ldm.getState().pinnedIssueId === null);
  assert.equal(await page.locator('.focus-dimmed, .card[data-relation=selected]').count(), 0);
  await toggle.uncheck();
  await page.reload(); await laidOut(page);
  assert.equal(await toggle.isChecked(), false);
  await page.locator('#issue-a').click();
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
  await page.keyboard.press('Escape');
  assert.equal(await pin(page), null);
});

test('invalid and unavailable view storage defaults to focus enabled and never blocks toggling', async t => {
  const page = await open(t); await laidOut(page);
  for (const value of ['{invalid', 'null', '{"focusView":"false"}']) {
    await page.evaluate(value => localStorage.setItem('ldm.view.v1', value), value);
    await page.reload(); await laidOut(page);
    assert.equal(await page.locator('#focus-view').isChecked(), true);
  }
  await page.addInitScript(() => Object.defineProperty(window, 'localStorage', {get() { throw new Error('Storage blocked'); }}));
  await page.reload(); await laidOut(page);
  await page.locator('#issue-a').click();
  await page.locator('#focus-view').uncheck();
  assert.equal(await pin(page), 'a');
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
});

test('background clicks clear but pans, cancellation, right-click and controls retain selection', async t => {
  const page = await open(t); await laidOut(page);
  for (const enabled of [true, false]) {
    await page.locator('#focus-view').setChecked(enabled);
    await page.locator('#issue-a').click();
    const p = await background(page), before = await page.locator('.graph').getAttribute('style');
    await page.mouse.move(p.x, p.y); await page.mouse.down();
    await page.mouse.move(p.x + 40, p.y + 30, {steps: 5}); await page.mouse.up();
    assert.equal(await pin(page), 'a');
    assert.notEqual(await page.locator('.graph').getAttribute('style'), before);
    // Returning to the origin is still a drag, not a click.
    await page.mouse.move(p.x, p.y); await page.mouse.down();
    await page.mouse.move(p.x + 30, p.y); await page.mouse.move(p.x, p.y); await page.mouse.up();
    assert.equal(await pin(page), 'a');
    for (const event of ['pointercancel', 'lostpointercapture']) {
      await page.mouse.move(p.x, p.y); await page.mouse.down();
      await page.locator('#map').dispatchEvent(event, {pointerId: 1, pointerType: 'mouse', isPrimary: true});
      await page.mouse.up();
      assert.equal(await pin(page), 'a', event);
      assert.equal(await page.locator('#map').evaluate(el => el.classList.contains('panning')), false);
    }
    await page.mouse.click(p.x, p.y, {button: 'right'});
    assert.equal(await pin(page), 'a');
    await page.locator('#issue-b').click({button: 'right'});
    assert.equal(await pin(page), 'a');
    for (const id of ['zoom-in', 'zoom-out', 'fit-map']) {
      await page.locator('#' + id).click(); await laidOut(page);
      assert.equal(await pin(page), 'a');
    }
    await page.locator('#status-key > summary').click();
    assert.equal(await pin(page), 'a');
    const end = await background(page);
    await page.mouse.move(end.x, end.y); await page.mouse.down();
    await page.mouse.move(end.x + 2, end.y + 2); await page.mouse.up();
    assert.equal(await pin(page), null, 'Small pointer jitter still counts as a click');
    assert.equal(await page.locator('.focus-dimmed').count(), 0);
  }
});

test('two-way relationships, self loops, independent search and readiness survive focus changes', async t => {
  const page = await open(t, 'cycles'); await laidOut(page);
  const snapshot = await page.evaluate(() => window.ldm.getState().snapshot);
  await page.locator('#issue-a').click();
  assert.equal(await page.locator('#issue-b').getAttribute('data-relation'), 'both');
  assert.equal(await page.locator('.edge[data-source=a][data-target=b]').getAttribute('data-highlight'), 'outgoing');
  assert.equal(await page.locator('.edge[data-source=b][data-target=a]').getAttribute('data-highlight'), 'incoming');
  assert.equal(await page.locator('#issue-b .relationship-label').innerText(), 'Prerequisite + dependent');
  assert.match(await page.locator('#issue-b').getAttribute('aria-label'), /Prerequisite of selection and depends on selection/);
  const frame = await page.locator('#issue-b').evaluate(el => {
    const s = getComputedStyle(el, '::after');
    return [s.borderTopColor, s.borderRightColor, s.borderWidth];
  });
  assert.deepEqual(frame, ['rgb(255, 145, 135)', 'rgb(110, 203, 255)', '2px']);
  assert.equal(await page.locator('#issue-c').getAttribute('data-relation'), 'none', 'Indirect descendants are unrelated');
  assert.equal(await page.locator('.edge[data-source=b][data-target=c]').evaluate(el => getComputedStyle(el).opacity), '0.14');
  await page.locator('#search').fill('OAUTH-c');
  assert.equal(await page.locator('#issue-c').evaluate(el => el.classList.contains('search-match') && el.classList.contains('focus-dimmed')), true);
  await page.locator('#focus-view').uncheck();
  assert.equal(await page.locator('#issue-b').getAttribute('data-relation'), 'both');
  assert.equal(await page.locator('#issue-b').evaluate(el => getComputedStyle(el).opacity), '0.35', 'Search dimming persists without focus dimming');
  await clearBackground(page);
  assert.equal(await page.locator('.card.dimmed').count(), 3);
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
  await page.locator('#search').fill('');
  await page.locator('#focus-view').check();
  await page.locator('#issue-d').focus(); await page.keyboard.press('Enter');
  assert.equal(await page.locator('#issue-d').getAttribute('data-relation'), 'selected');
  assert.equal(await page.locator('#issue-d .relationship-label').innerText(), 'Selected');
  assert.equal(await page.locator('.card.in-cycle').count(), 3);
  assert.deepEqual(await page.evaluate(() => window.ldm.getState().snapshot), snapshot, 'Selection never changes analysis/readiness');
});

test('hidden and unavailable neighbours remain honest in the map and sidebar', async t => {
  const page = await open(t, 'external-unreadable'); await laidOut(page);
  await page.locator('#issue-a').click();
  const before = await page.locator('#issue-a .card-dependencies').innerText();
  assert.equal(await page.locator('.card').count(), 1);
  assert.equal(await page.locator('.card[data-relation=incoming], .card[data-relation=outgoing]').count(), 0);
  assert.equal(await page.locator('.relations button:disabled').count(), 3);
  assert.equal(await page.getByText('Hidden by visibility filters', {exact: true}).count(), 3);
  assert.match(await page.locator('#detail-content').innerText(), /stale or partial/);
  await page.locator('#show-context').check(); await laidOut(page);
  assert.equal(await pin(page), 'a');
  assert.equal(await page.locator('.card[data-relation=incoming]').count(), 2);
  assert.equal(await page.locator('#issue-unreadable').getAttribute('data-relation'), 'incoming');
  assert.equal(await page.locator('#issue-outgoing').getAttribute('data-relation'), 'outgoing');
  assert.equal(await page.locator('#issue-a .card-dependencies').innerText(), before);
  await page.locator('#issue-incoming').click();
  assert.match(await page.locator('#detail-content').innerText(), /own dependencies have not been fully loaded/);
  await page.locator('#show-context').uncheck(); await laidOut(page);
  assert.equal(await pin(page), null);
  assert.equal(await page.locator('.focus-dimmed').count(), 0);
});

test('relationship labels, outlines and completed edges fit dense long-card graphs without relayout', async t => {
  const snapshot = clone(fixtureData('reference').cases[0].expected);
  snapshot.nodes.find(n => n.id === 'i14').issue.title = 'Long selected title '.repeat(20);
  const page = await open(t, 'reference', page => page.route('**/api/v1/map', route => reply(route, snapshot)));
  await laidOut(page);
  await page.evaluate(() => { window.layoutEvents = 0; document.getElementById('map').addEventListener('ldm:layout', () => window.layoutEvents++); });
  for (const width of [1440, 390]) {
    await page.setViewportSize({width, height: 1100});
    await page.locator('#fit-map').click(); await laidOut(page);
    await page.locator('#zoom-out').click();
    const before = await page.locator('.card').evaluateAll(cards => cards.map(c => c.getAttribute('style')));
    const layouts = await page.evaluate(() => window.layoutEvents);
    for (const id of ['i14', 'i16', 'i25']) {
      await page.evaluate(id => window.ldm.selectIssue(id, {focusDetails: false}), id);
      assert.deepEqual(await page.locator('.card').evaluateAll(cards => cards.map(c => c.getAttribute('style'))), before);
      const overlap = await page.locator('.card').evaluateAll(cards => {
        const rects = cards.map(c => c.getBoundingClientRect());
        return cards.flatMap((c, i) => {
          const label = c.querySelector('.relationship-label');
          if (getComputedStyle(label).display === 'none') return [];
          const r = label.getBoundingClientRect();
          return rects.flatMap((other, j) => i !== j && r.left < other.right && r.right > other.left && r.top < other.bottom && r.bottom > other.top ? [c.id + '/' + cards[j].id] : []);
        });
      });
      assert.deepEqual(overlap, [], 'Relationship labels never cover adjacent cards');
    }
    assert.equal(await page.evaluate(() => window.layoutEvents), layouts);
    assert.equal(await page.locator('#issue-i25').evaluate(el => getComputedStyle(el).borderLeftWidth), '8px');
    assert.equal(await page.locator('#issue-i12 .relationship-label').innerText(), 'Prerequisite · Done / satisfied');
    assert.equal(await page.locator('.edge[data-source=i12][data-target=i25]').evaluate(el => getComputedStyle(el).strokeDasharray), '5px, 5px');
    assert.match(await page.locator('#issue-i25 .card-dependencies').innerText(), /Blocked/);
    if (process.env.LDM_SCREENSHOTS) await page.locator('#workspace').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, `selection-focus-${width}.png`)});
  }
});


test('showcase traces every upstream branch and distinguishes completed links in both focus modes', async t => {
  const page = await open(t, 'showcase'); await laidOut(page);
  assert.equal(await page.locator('.card').count(), 25);
  const snapshot = await page.evaluate(() => window.ldm.getState().snapshot);
  const positions = await page.locator('.card').evaluateAll(cards => cards.map(c => c.getAttribute('style')));
  await page.evaluate(() => window.ldm.selectIssue('ship-04', {focusDetails: false}));
  const active = ['ship-02', 'ship-03', 'ship-06', 'ship-08'];
  const completed = ['ship-01', 'ship-05', 'ship-07', 'ship-09'];
  const blockers = ['ship-02->ship-03', 'ship-03->ship-04', 'ship-06->ship-04', 'ship-08->ship-06'];
  const satisfied = ['ship-01->ship-02', 'ship-05->ship-03', 'ship-05->ship-07', 'ship-07->ship-04', 'ship-09->ship-08'];
  const edge = id => page.locator(`.edge[data-edge-id="${id}"]`);
  const style = locator => locator.evaluate(el => {
    const css = getComputedStyle(el);
    return {stroke: css.stroke, width: css.strokeWidth, dash: css.strokeDasharray, opacity: css.opacity};
  });
  for (const focus of [true, false, true]) {
    await page.locator('#focus-view').setChecked(focus);
    assert.deepEqual(await page.locator('.card[data-relation=incoming]').evaluateAll(cards => cards.map(c => c.dataset.issueId).sort()), active);
    assert.deepEqual(await page.locator('.edge[data-highlight=incoming]').evaluateAll(edges => edges.map(e => e.dataset.edgeId).sort()), blockers);
    for (const id of active) {
      assert.equal(await page.locator('#issue-' + id).evaluate(el => getComputedStyle(el, '::after').borderTopColor), 'rgb(255, 145, 135)');
      assert.equal(await page.locator('#issue-' + id).evaluate(el => getComputedStyle(el).opacity), '1');
    }
    for (const id of completed) {
      assert.equal(await page.locator('#issue-' + id).getAttribute('data-relation'), 'satisfied');
      assert.equal(await page.locator('#issue-' + id).evaluate(el => getComputedStyle(el).opacity), focus ? '0.26' : '1');
    }
    for (const id of blockers) assert.deepEqual(await style(edge(id)), {stroke: 'rgb(255, 145, 135)', width: '2.5px', dash: 'none', opacity: '1'});
    for (const id of satisfied) {
      assert.deepEqual(await style(edge(id)), {stroke: 'rgb(173, 187, 204)', width: '2.5px', dash: '5px, 5px', opacity: '1'});
      assert.equal(await edge(id).getAttribute('marker-end'), 'url(#arrow-satisfied)');
    }
    assert.equal(await page.locator('#issue-ship-10').getAttribute('data-relation'), 'none', 'A sibling of the selected node is not upstream');
    assert.equal(await page.locator('#issue-ship-22').getAttribute('data-relation'), 'none', 'Indirect dependents stay unrelated');
    assert.equal(await edge('ship-03->ship-10').getAttribute('data-highlight'), 'muted');
    assert.equal(await edge('ship-04->ship-11').getAttribute('data-highlight'), 'outgoing');
    assert.deepEqual(await page.locator('.card').evaluateAll(cards => cards.map(c => c.getAttribute('style'))), positions);
    if (process.env.LDM_SCREENSHOTS) await page.locator('#workspace').screenshot({path: path.join(process.env.LDM_SCREENSHOTS, `showcase-${focus ? 'focus' : 'overview'}.png`)});
  }
  assert.deepEqual(await page.evaluate(() => window.ldm.getState().snapshot), snapshot);
  await page.locator('#show-context').check(); await laidOut(page);
  assert.equal(await page.locator('#issue-ship-28').getAttribute('data-relation'), 'incoming');
  assert.equal(await edge('ship-28->ship-06').getAttribute('data-highlight'), 'incoming');
  await page.evaluate(() => window.ldm.selectIssue('ship-17', {focusDetails: false}));
  await page.locator('#show-canceled').check(); await laidOut(page);
  assert.equal(await page.locator('#issue-ship-15').getAttribute('data-relation'), 'incoming');
  assert.equal(await edge('ship-15->ship-14').evaluate(el => getComputedStyle(el).strokeDasharray), 'none', 'Cancelled is not completed');
  await page.evaluate(() => window.ldm.selectIssue('ship-26', {focusDetails: false}));
  for (const id of ['ship-24->ship-25', 'ship-25->ship-24', 'ship-25->ship-26']) assert.equal(await edge(id).getAttribute('data-highlight'), 'incoming');
  assert.equal(await page.locator('#issue-ship-24').getAttribute('data-relation'), 'incoming');
  assert.equal(await page.locator('#issue-ship-25').getAttribute('data-relation'), 'incoming');
  await page.keyboard.press('Escape');
  assert.equal(await page.locator('.focus-dimmed, .edge[data-highlight=incoming], .edge[data-highlight=satisfied]').count(), 0);
  assert.equal(await edge('ship-24->ship-25').getAttribute('data-highlight'), 'cycle');
});
