const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync, readdirSync} = require('node:fs');
const path = require('node:path');
const fixtureRoot = path.join(__dirname, '../../internal/fixtures/data');
const snapshotModule = import('../snapshot.js');
const fixture = name => JSON.parse(readFileSync(path.join(fixtureRoot, `${name}.json`)));
for (const file of readdirSync(fixtureRoot).filter(f => f.endsWith('.json'))) {
  const f = JSON.parse(readFileSync(path.join(fixtureRoot, file)));
  for (const c of f.cases) test(`cached graph agrees with Go fixture: ${file}/${c.name}`, async () => {
    const {projectSnapshots} = await snapshotModule;
    const expected = c.expected;
    const actual = projectSnapshots([expected], expected.selection, c.input.review);
    for (const key of ['nodes', 'edges', 'counts', 'cycles', 'longestChain']) assert.deepEqual(actual[key], expected[key], key);
    assert.deepEqual(actual.meta, expected.meta);
  });
}
test('cached All projects every recorded milestone combination without losing isolated issues', async () => {
  const {SnapshotCache} = await snapshotModule, cache = new SnapshotCache(), f = fixture('no-milestone');
  cache.add(f.cases[0].expected);
  for (const c of f.cases) {
    assert.equal(cache.missing(c.expected.selection), null);
    const actual = cache.project(c.expected.selection, c.input.review);
    for (const key of ['nodes','edges','counts','cycles','longestChain']) assert.deepEqual(actual[key],c.expected[key],`${c.name}/${key}`);
  }
});
test('incremental cache enumerates only new milestones; context and partial data never count as coverage', async () => {
  const {SnapshotCache, projectSnapshots} = await snapshotModule, cache = new SnapshotCache(), f = fixture('no-milestone');
  const all = f.cases[0].expected, m1 = {...all.selection, milestones:{mode:'explicit',ids:['m1'],includeNoMilestone:false}};
  const both = {...m1, milestones:{...m1.milestones,ids:['m1','m2']}};
  cache.add(projectSnapshots([all],m1));
  assert.deepEqual(cache.missing(both).milestones.ids,['m2']);
  const m2 = {...both,milestones:{...both.milestones,ids:['m2']}};
  cache.add(projectSnapshots([all],m2));
  assert.equal(cache.missing(both),null);
  assert.deepEqual(cache.project(both), projectSnapshots([all],both));
  cache.clear();
  const partial = structuredClone(all); partial.meta.completeness.relations = false;
  cache.add(partial); assert.deepEqual(cache.missing(all.selection),all.selection);
  const external = fixture('external-unreadable').cases[0].expected;
  cache.add(external); assert.ok(cache.missing(external.selection));
});
test('latest empty enumeration replaces earlier membership and refresh clears coverage', async () => {
  const {SnapshotCache} = await snapshotModule, cache = new SnapshotCache(), all = fixture('no-milestone').cases[0].expected;
  cache.add(all);
  const empty = structuredClone(all); empty.nodes=[]; empty.edges=[];
  cache.add(empty);
  assert.deepEqual(cache.project(all.selection).nodes,[]);
  cache.clear(); assert.deepEqual(cache.missing(all.selection),all.selection);
});

test('incrementally merged dependency scopes retain context, cycles, readiness and all tied chains', async () => {
  const {SnapshotCache,projectSnapshots} = await snapshotModule;
  for (const name of ['reference','cycles','tied-chains','workflow-states']) {
    const c = fixture(name).cases[0], all = structuredClone(c.expected);
    // Partition the primary issues across artificial milestones to exercise
    // dependencies crossing each side, using the independent fixture analysis.
    let index=0;
    for (const n of all.nodes) if (n.scope==='primary') n.issue.milestoneId = index++%2 ? 'odd' : 'even';
    const selection={...all.selection,milestones:{mode:'explicit',ids:['even','odd'],includeNoMilestone:false}};
    const cache=new SnapshotCache();
    const pieces = ['even','odd'].map(id => projectSnapshots([all], {...selection,milestones:{...selection.milestones,ids:[id]}}, c.input.review));
    if (Object.values(all.meta.completeness).every(Boolean)) {
      pieces.forEach(s=>cache.add(s));
      assert.equal(cache.missing(selection),null);
      const expected=projectSnapshots([all],selection,c.input.review), actual=cache.project(selection,c.input.review);
      for (const key of ['nodes','edges','counts','cycles','longestChain']) assert.deepEqual(actual[key],expected[key],name+'/'+key);
    }
  }
});

test('older context arriving after a newer primary cannot close a reopened blocker', async () => {
  const {SnapshotCache, projectSnapshots} = await snapshotModule;
  const fresh = structuredClone(fixture('no-milestone').cases[0].expected);
  fresh.nodes = fresh.nodes.filter(n => ['a','b'].includes(n.id));
  fresh.edges = [{id:'a->b',source:'a',target:'b',relationIds:['ab']}];
  fresh.meta.fetchedAt = fresh.meta.lastSuccessfulAt = '2026-12-09T12:00:00Z';
  for (const n of fresh.nodes) {
    n.issue.state = {id:'unstarted',name:'Todo',type:'unstarted',color:'#cccccc'};
    n.issue.updatedAt = '2026-12-09T11:59:00Z';
  }
  const old = structuredClone(fresh);
  old.meta.fetchedAt = old.meta.lastSuccessfulAt = '2026-12-09T10:00:00Z';
  old.nodes[0].issue.updatedAt = '2026-12-09T09:59:00Z';
  old.nodes[0].issue.state = {id:'completed',name:'Done',type:'completed',color:'#cccccc'};
  const selection = ids => ({...fresh.selection,milestones:{mode:'explicit',ids,includeNoMilestone:false}});
  const newerPrimary = projectSnapshots([fresh],selection(['m1']));
  const olderContext = projectSnapshots([old],selection(['m2']));
  assert.equal(olderContext.nodes.find(n=>n.id==='b').readiness.status,'clear');
  const laterFetch = structuredClone(olderContext);
  laterFetch.meta.fetchedAt = laterFetch.meta.lastSuccessfulAt = '2026-12-09T13:00:00Z';
  for (const order of [[newerPrimary,olderContext],[olderContext,newerPrimary],[newerPrimary,laterFetch]]) {
    const cache = new SnapshotCache();
    cache.add(order[0]);
    const merged = cache.project(selection(['m1','m2']),undefined,order[1]);
    assert.equal(merged.nodes.find(n=>n.id==='a').issue.state.type,'unstarted');
    assert.equal(merged.nodes.find(n=>n.id==='b').readiness.status,'blocked');
    assert.deepEqual(merged.longestChain.nodeIds,['a','b']);
    assert.equal(merged.longestChain.length,2);
    cache.add(order[1]);
    assert.deepEqual(cache.project(selection(['m1','m2'])),merged,'Later toggles retain the fresher evidence');
  }
});

test('older scope enumeration arriving last cannot restore removed membership', async () => {
  const {SnapshotCache} = await snapshotModule, cache = new SnapshotCache();
  const old = structuredClone(fixture('no-milestone').cases[0].expected);
  const fresh = structuredClone(old);
  old.meta.fetchedAt = old.meta.lastSuccessfulAt = '2026-12-09T10:00:00Z';
  fresh.meta.fetchedAt = fresh.meta.lastSuccessfulAt = '2026-12-09T12:00:00Z';
  fresh.nodes=[]; fresh.edges=[];
  cache.add(fresh); cache.add(old);
  assert.deepEqual(cache.project(fresh.selection).nodes,[]);
});
