const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const dagre = require('../vendor/dagre-1.1.8.min.js');
const source = readFileSync(path.join(__dirname, '../layout-worker.js'), 'utf8');

function layout(nodes, edges = [], viewport = {width: 1920, height: 1080}) {
  const messages = [];
  const worker = vm.createContext({dagre, performance, importScripts() {}, self: {postMessage: message => messages.push(structuredClone(message))}});
  vm.runInContext(source, worker);
  const input = structuredClone({generation: 7, nodes, edges, viewport}), before = structuredClone(input);
  worker.self.onmessage({data: input});
  assert.deepEqual(input, before, 'Layout must not mutate domain data');
  assert.ok(messages.every(message => message.generation === 7));
  assert.ok(messages.at(-1).result, messages.at(-1).error);
  return messages.at(-1).result;
}
const cards = n => Array.from({length: n}, (_, i) => ({id: `n${String(i).padStart(3, '0')}`, width: 284, height: 122, displayStatus: 'startable', group: 'm1'}));
const edge = (a, b, id = `${a}->${b}`) => ({id, source: a, target: b});
const fit = (result, viewport = {width: 1920, height: 1080}) => Math.min(1, (viewport.width - 32) / result.width, (viewport.height - 32) / result.height);
function geometry(result, nodes, edges = []) {
  assert.deepEqual(result.nodes.map(n => n.id).sort(), nodes.map(n => n.id).sort());
  assert.deepEqual(result.edges.map(e => [e.id, e.source, e.target]).sort(), edges.map(e => [e.id, e.source, e.target]).sort());
  for (const a of result.nodes) {
    assert.ok([a.x, a.y, a.width, a.height].every(Number.isFinite), a.id);
    assert.ok(a.x - a.width / 2 >= 0 && a.y - a.height / 2 >= 0, a.id);
    assert.ok(a.x + a.width / 2 <= result.width && a.y + a.height / 2 <= result.height, a.id);
    for (const b of result.nodes) {
      if (a.id === b.id) continue;
      assert.ok(Math.abs(a.x - b.x) >= (a.width + b.width) / 2 || Math.abs(a.y - b.y) >= (a.height + b.height) / 2, `${a.id} overlaps ${b.id}`);
    }
  }
  const byId = new Map(result.nodes.map(n => [n.id, n]));
  for (const e of result.edges) {
    assert.ok(e.points.length >= 2);
    for (const p of e.points) {
      assert.ok(Number.isFinite(p.x) && Number.isFinite(p.y), e.id);
      assert.ok(p.x >= 0 && p.y >= 0 && p.x <= result.width && p.y <= result.height, e.id);
    }
    for (const [id, p] of [[e.source, e.points[0]], [e.target, e.points.at(-1)]]) {
      const n = byId.get(id), dx = Math.abs(p.x - n.x), dy = Math.abs(p.y - n.y);
      assert.ok(dx <= n.width / 2 + .001 && dy <= n.height / 2 + .001, `${e.id} misses ${id}`);
      assert.ok(Math.abs(dx - n.width / 2) < .001 || Math.abs(dy - n.height / 2) < .001, `${e.id} must end on the card boundary`);
    }
  }
}

test('unrelated cards form a viewport-shaped grid at the best available zoom', () => {
  for (const [count, viewport] of [[12, {width:1280,height:800}], [176, {width:1920,height:1080}], [93, {width:800,height:1200}], [1, {width:390,height:700}]]) {
    const nodes = cards(count), result = layout(nodes, [], viewport);
    geometry(result, nodes);
    // Compare with every possible column count, including portrait viewports.
    let optimal = 0;
    for (let columns = 1; columns <= count; columns++) {
      optimal = Math.max(optimal, fit({width: columns * 308 - 24 + 64, height: Math.ceil(count / columns) * 162 - 40 + 64}, viewport));
    }
    assert.ok(fit(result, viewport) >= optimal - .00001, `${count} cards: ${fit(result, viewport)} < ${optimal}`);
    if (count > 1) {
      assert.ok(new Set(result.nodes.map(n => n.x)).size > 1);
      assert.ok(new Set(result.nodes.map(n => n.y)).size > 1);
    }
    if (count === 12) assert.equal(fit(result, viewport), 1, 'Fits without zooming out');
    if (count === 176) assert.ok(fit(result, viewport) > .45, 'Regression: previously about 3%');
  }
});

test('progress orders grid rows, milestone groups stay adjacent, and input order is irrelevant', () => {
  const nodes = cards(30).map((node, i) => ({...node, displayStatus: i % 3 === 0 ? 'done' : i % 3 === 1 ? 'in_progress' : 'blocked', group: i % 2 ? 'm2' : 'm1'}));
  const result = layout(nodes), shuffled = layout([...nodes].reverse());
  const readingOrder = ns => [...ns].sort((a, b) => a.y - b.y || a.x - b.x);
  assert.deepEqual(readingOrder(result.nodes), readingOrder(shuffled.nodes));
  const sequence = readingOrder(result.nodes).map(n => nodes.find(node => node.id === n.id));
  assert.deepEqual(sequence.map(n => n.displayStatus), [...Array(10).fill('done'), ...Array(10).fill('in_progress'), ...Array(10).fill('blocked')]);
  assert.deepEqual(sequence.slice(0, 10).map(n => n.group), [...Array(5).fill('m1'), ...Array(5).fill('m2')]);
});

test('176 cards / 54 edges pack islands alongside isolated cards without losing routes', () => {
  const nodes = cards(176).map((n, i) => ({...n, height: i % 7 ? 122 : 146, displayStatus: i < 40 ? 'done' : 'blocked'}));
  const edges = [];
  for (let i = 0; i < 72; i += 4) for (let j = 0; j < 3; j++) edges.push(edge(nodes[i + j].id, nodes[i + j + 1].id));
  const result = layout(nodes, edges);
  geometry(result, nodes, edges);
  assert.ok(fit(result) > .35, `Sparse map fit: ${fit(result)}`);
  assert.ok(result.width / result.height < 2.5 && result.width / result.height > 1.2);
  assert.ok(result.edges.every(e => e.points.at(-1).y > e.points[0].y));
  const shuffled = layout([...nodes].reverse(), [...edges].reverse());
  assert.deepEqual([...result.nodes].sort((a,b) => a.id.localeCompare(b.id)), [...shuffled.nodes].sort((a,b) => a.id.localeCompare(b.id)));
});

test('dependencies override done-at-top bias; cycles, parallel arcs and self-loops retain endpoints', () => {
  const nodes = cards(8);
  nodes[1].displayStatus = 'done';
  const edges = [edge('n000','n001'), edge('n002','n003'), edge('n003','n004'), edge('n004','n002'), edge('n005','n005'), edge('n006','n007','parallel-1'), edge('n006','n007','parallel-2')];
  const result = layout(nodes, edges);
  geometry(result, nodes, edges);
  assert.ok(result.nodes[0].y < result.nodes[1].y, 'A completed dependent can stay below its unfinished blocker');
});

test('real fixture clusters preserve card bounds and route endpoints', () => {
  for (const name of ['reference', 'cycles', 'external-unreadable', 'workflow-states']) {
    const snapshot = JSON.parse(readFileSync(path.join(__dirname, '../../internal/fixtures/data', `${name}.json`))).cases[0].expected;
    const nodes = snapshot.nodes.map(n => ({id:n.id,width:284,height:n.scope === 'primary' ? 122 : 146,displayStatus:n.displayStatus,group:n.issue?.milestoneId}));
    geometry(layout(nodes, snapshot.edges), nodes, snapshot.edges);
  }
});

test('empty snapshots finish without a layout failure', () => {
  const result = layout([]);
  assert.deepEqual(result.nodes, []); assert.deepEqual(result.edges, []);
});
