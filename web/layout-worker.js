// The only layout dependency is embedded by Go and loaded from this origin.
importScripts("./vendor/dagre-1.1.8.min.js");

// Reserve room for relationship labels and focus rings even when unselected.
// Selection decorates existing geometry; it must never require a new layout.
const gap = 24, rowGap = 40, margin = 32;
const progress = {done: 0, canceled: 1, review: 2, in_progress: 3};
const compare = (a, b) => a < b ? -1 : a > b ? 1 : 0;
const priority = node => progress[node.displayStatus] ?? 4;
const order = (a, b) => priority(a) - priority(b) || compare(a.group || "", b.group || "") || compare(a.id, b.id);

// Keep dependency islands intact. Isolated cards are individual tiles, so they
// can fill rows beside an island instead of stretching its first rank forever.
function components(nodes, edges) {
  const adjacent = new Map(nodes.map(node => [node.id, []]));
  for (const edge of edges) {
    adjacent.get(edge.source).push(edge.target);
    adjacent.get(edge.target).push(edge.source);
  }
  const membership = new Map(), groups = [];
  for (const node of nodes) {
    if (membership.has(node.id)) continue;
    const group = {nodes: [], edges: []}, pending = [node.id];
    membership.set(node.id, group); groups.push(group);
    while (pending.length) {
      for (const id of adjacent.get(pending.pop())) {
        if (!membership.has(id)) { membership.set(id, group); pending.push(id); }
      }
    }
  }
  for (const node of nodes) membership.get(node.id).nodes.push(node);
  for (const edge of edges) membership.get(edge.source).edges.push(edge);
  return groups;
}

function arrange(group, tileHeight) {
  const nodes = group.nodes.sort(order);
  const first = nodes[0];
  const metadata = {id: first.id, group: first.group || "",
    priority: nodes.reduce((sum, node) => sum + priority(node), 0) / nodes.length};
  if (!group.edges.length) {
    return {...metadata, width: first.width, height: tileHeight,
      nodes: [{...first, x: first.width / 2, y: first.height / 2}], edges: []};
  }
  const graph = new dagre.graphlib.Graph({multigraph: true});
  // Rank each island independently; dense maps still use the bounded-cost
  // ranker. Dependency direction takes precedence over the progress preference.
  const ranker = nodes.length <= 120 && group.edges.length <= 500 ? "network-simplex" : "longest-path";
  graph.setGraph({rankdir: "TB", ranker, nodesep: gap, edgesep: 8, ranksep: 40, marginx: 0, marginy: 0});
  for (const node of nodes) graph.setNode(node.id, {width: node.width, height: node.height});
  for (const edge of group.edges) graph.setEdge(edge.source, edge.target, {}, edge.id);
  dagre.layout(graph);
  // Read routes using original endpoints: Dagre restores any arcs it reverses
  // internally to rank cycles. Domain edges and analysis are never mutated.
  return {...metadata, width: graph.graph().width, height: graph.graph().height,
    nodes: nodes.map(node => ({id: node.id, ...graph.node(node.id)})),
    edges: group.edges.map(edge => ({...edge, points: graph.edge({v: edge.source, w: edge.target, name: edge.id}).points}))};
}

// A skyline packs rectangles into aligned rows/columns and fills space beside
// taller dependency islands. Tiles cannot overlap, including connector routes
// inside each island's bounds. Earlier (more complete) groups get first choice
// of the highest available space, without forcing global status swimlanes.
function pack(blocks, width) {
  let skyline = [{x: 0, end: width + gap, y: 0}];
  const placements = [];
  let right = 0, bottom = 0;
  for (const block of blocks) {
    let best;
    for (let i = 0; i < skyline.length; i++) {
      const x = skyline[i].x;
      if (x + block.width > width + .001) continue;
      const end = x + block.width + gap;
      let y = skyline[i].y;
      for (let j = i + 1; j < skyline.length && skyline[j].x < end; j++) y = Math.max(y, skyline[j].y);
      if (!best || y < best.y) best = {x, y, end};
    }
    const {x, y, end} = best;
    placements.push({block, x, y});
    right = Math.max(right, x + block.width); bottom = Math.max(bottom, y + block.height);
    const next = [];
    for (const segment of skyline) {
      if (segment.end <= x || segment.x >= end) next.push(segment);
      else {
        if (segment.x < x) next.push({...segment, end: x});
        if (segment.end > end) next.push({...segment, x: end});
      }
    }
    next.push({x, end, y: y + block.height + rowGap});
    next.sort((a, b) => a.x - b.x);
    skyline = [];
    for (const segment of next) {
      const last = skyline.at(-1);
      if (last && last.y === segment.y && last.end === segment.x) last.end = segment.end;
      else skyline.push(segment);
    }
  }
  return {placements, width: right + margin * 2, height: bottom + margin * 2};
}

function compact(blocks, viewport) {
  const available = {width: Math.max(1, viewport.width - 32), height: Math.max(1, viewport.height - 32)};
  const ratio = available.width / available.height;
  const widest = Math.max(...blocks.map(block => block.width));
  const area = blocks.reduce((sum, block) => sum + (block.width + gap) * (block.height + rowGap), 0);
  const ideal = Math.sqrt(area * ratio);
  const widths = new Set([widest, Math.max(widest, available.width - margin * 2)]);
  // Include exact grid widths (no rounding past a column boundary), plus a
  // bounded search around the viewport-shaped footprint for mixed-size islands.
  const narrowest = Math.min(...blocks.map(block => block.width));
  const columns = Math.min(blocks.length, Math.ceil(ideal / (narrowest + gap) * 2) + 2);
  for (let col = 1; col <= columns; col++) widths.add(Math.max(widest, col * (narrowest + gap) - gap));
  for (let step = -8; step <= 8; step++) widths.add(Math.max(widest, ideal * 1.12 ** step));
  let best;
  for (const width of widths) {
    const packed = pack(blocks, width);
    const zoom = Math.min(1, available.width / packed.width, available.height / packed.height);
    const shape = Math.abs(Math.log((packed.width / packed.height) / ratio));
    if (!best || zoom > best.zoom + 1e-9 || (Math.abs(zoom - best.zoom) <= 1e-9 && shape < best.shape)) {
      best = {...packed, zoom, shape};
    }
  }
  return best;
}

self.onmessage = ({data: {generation, nodes, edges, viewport = {width: 1280, height: 800}}}) => {
  const started = performance.now();
  try {
    self.postMessage({generation, stage: "Arranging dependency groups"});
    if (!nodes.length) {
      self.postMessage({generation, result: {width: 0, height: 0, nodes: [], edges: [], layoutMs: performance.now() - started}});
      return;
    }
    const groups = components([...nodes].sort(order), [...edges].sort((a, b) => compare(a.id, b.id)));
    const tileHeight = Math.max(0, ...groups.filter(group => !group.edges.length).map(group => group.nodes[0].height));
    const blocks = groups.map(group => arrange(group, tileHeight));
    blocks.sort((a, b) => a.priority - b.priority || compare(a.group, b.group) || b.height - a.height || compare(a.id, b.id));
    self.postMessage({generation, stage: "Packing cards to fit the viewport"});
    const packed = compact(blocks, viewport);
    const positioned = new Map(), routed = new Map();
    for (const {block, x, y} of packed.placements) {
      const dx = x + margin, dy = y + margin;
      for (const node of block.nodes) positioned.set(node.id, {...node, x: node.x + dx, y: node.y + dy});
      for (const edge of block.edges) routed.set(edge.id, {...edge, points: edge.points.map(point => ({x: point.x + dx, y: point.y + dy}))});
    }
    self.postMessage({generation, result: {
      width: packed.width, height: packed.height,
      nodes: nodes.map(node => positioned.get(node.id)), edges: edges.map(edge => routed.get(edge.id)),
      layoutMs: performance.now() - started,
    }});
  } catch {
    self.postMessage({generation, error: "Layout could not be completed. No issues were omitted. Retry layout or choose a smaller scope."});
  }
};
