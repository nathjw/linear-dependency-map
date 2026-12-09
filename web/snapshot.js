// Tab-local snapshots: selectors may change freely, but only Load applies them.
// A cache entry includes every direct dependency for its primary issues. Context
// alone never establishes that another milestone's issues have been enumerated.
const clone = value => structuredClone(value);
const complete = snapshot => Object.values(snapshot.meta.completeness).every(Boolean) && !snapshot.meta.stale;
const sameProject = (a, b) => a.teamId === b.teamId && a.projectId === b.projectId;
const matches = (milestones, id) => milestones.mode === "all" || (id == null ? milestones.includeNoMilestone : milestones.ids.includes(id));
const terminal = node => ["completed", "canceled"].includes(node.issue?.state.type);
const known = type => ["triage", "backlog", "unstarted", "started"].includes(type);
const sorted = values => [...new Set(values)].sort();
const timestamp = value => Date.parse(value) || 0;

export class SnapshotCache {
  entries = [];
  clear() { this.entries = []; }
  add(snapshot) {
    if (!complete(snapshot)) return;
    this.entries.push(clone(snapshot));
    // Keep only the active team/project and bound memory in this browser tab.
    this.entries = this.entries.filter(s => sameProject(s.selection, snapshot.selection)).slice(-64);
  }
  missing(selection) {
    const scopes = this.entries.filter(s => sameProject(s.selection, selection)).map(s => s.selection.milestones);
    if (scopes.some(m => m.mode === "all")) return null;
    if (selection.milestones.mode === "all") return clone(selection);
    const m = selection.milestones;
    const ids = m.ids.filter(id => !scopes.some(scope => matches(scope, id)));
    const includeNoMilestone = m.includeNoMilestone && !scopes.some(scope => matches(scope, null));
    return ids.length || includeNoMilestone ? {...clone(selection), milestones: {mode: "explicit", ids, includeNoMilestone}} : null;
  }
  project(selection, review, extra) {
    const sources = this.entries.filter(s => sameProject(s.selection, selection));
    if (extra) sources.push(extra);
    return projectSnapshots(sources, selection, review);
  }
}

// Rebuild the selected graph from cached evidence. Retain isolated primary
// issues and only edges touching primary issues, exactly as the Go builder does.
export function projectSnapshots(sources, selection, review = {stateIdsByTeam: {}}) {
  // A server-cache response can arrive after a fresh load while containing
  // older evidence. Order enumerations by fetch time, never response order.
  const relevant = sources.filter(s => sameProject(s.selection, selection))
    .sort((a, b) => timestamp(a.meta.fetchedAt) - timestamp(b.meta.fetchedAt));
  if (!relevant.length) throw new Error("No cached issues are available for this project.");
  // The latest enumeration of a milestone replaces older membership, including
  // deleted or moved issues. An empty milestone is still an enumerated scope.
  const owners = new Map();
  const ids = sorted(relevant.flatMap(s => s.nodes.filter(n => n.scope === "primary").map(n => n.issue.milestoneId)));
  for (const id of [...ids, null]) {
    for (const s of relevant) if (matches(s.selection.milestones, id)) owners.set(id, s);
  }
  const primary = new Set(), nodes = new Map(), edges = new Map();
  for (const s of relevant) for (const n of s.nodes) {
    const previous = nodes.get(n.id);
    // updatedAt identifies the issue version independently of when each scope
    // was fetched. Equal versions use the later fetch (the sources are sorted).
    if (!previous?.issue || !n.issue || timestamp(n.issue.updatedAt) >= timestamp(previous.issue.updatedAt)) nodes.set(n.id, clone(n));
    if (n.scope === "primary" && owners.get(n.issue.milestoneId) === s && matches(selection.milestones, n.issue.milestoneId)) primary.add(n.id);
  }
  for (const id of primary) {
    const issue = nodes.get(id).issue;
    if (!issue || issue.archived || issue.teamId !== selection.teamId || issue.projectId !== selection.projectId || !matches(selection.milestones, issue.milestoneId)) primary.delete(id);
  }
  for (const s of relevant) {
    const owned = new Set(s.nodes.filter(n => n.scope === "primary" && primary.has(n.id) && owners.get(n.issue.milestoneId) === s).map(n => n.id));
    for (const e of s.edges) if (owned.has(e.source) || owned.has(e.target)) edges.set(e.id, clone(e));
  }
  const kept = new Set(primary);
  for (const e of edges.values()) { kept.add(e.source); kept.add(e.target); }
  // Retain conservative metadata from every contributing scope, including an
  // older partial response and issue versions retained from older fetches.
  const used = relevant;
  const meta = clone(used[0].meta);
  meta.fetchedAt = used.map(s => s.meta.fetchedAt).sort((a, b) => new Date(a) - new Date(b))[0];
  meta.lastSuccessfulAt = used.every(s => s.meta.lastSuccessfulAt) ? used.map(s => s.meta.lastSuccessfulAt).sort((a, b) => new Date(a) - new Date(b))[0] : null;
  meta.stale = used.some(s => s.meta.stale);
  for (const key of Object.keys(meta.completeness)) meta.completeness[key] = used.every(s => s.meta.completeness[key]);
  meta.warnings = [...new Map(used.flatMap(s => s.meta.warnings).map(w => [JSON.stringify(w), clone(w)])).values()];
  const result = {meta, selection: clone(selection), nodes: [...kept].sort().map(id => nodes.get(id)),
    edges: [...edges.values()].sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0), counts: {primary: 0, context: 0, unavailable: 0}};
  for (const n of result.nodes) {
    if (n.issue) {
      n.scope = primary.has(n.id) ? "primary" : "context";
      n.contextReasons = [];
      if (n.issue.archived) n.contextReasons.push("archived");
      if (!matches(selection.milestones, n.issue.milestoneId)) n.contextReasons.push("milestone");
      if (n.issue.projectId !== selection.projectId) n.contextReasons.push("project");
      if (n.issue.teamId !== selection.teamId) n.contextReasons.push("team");
    }
    result.counts[n.scope]++;
  }
  analyze(result, review);
  return result;
}

function analyze(graph, review) {
  const nodes = new Map(graph.nodes.map(n => [n.id, n])), incoming = new Map(), outgoing = new Map();
  for (const n of graph.nodes) { incoming.set(n.id, []); outgoing.set(n.id, []); }
  for (const e of graph.edges) { incoming.get(e.target).push(e); outgoing.get(e.source).push(e); }
  const isComplete = Object.values(graph.meta.completeness).every(Boolean);
  for (const n of graph.nodes) {
    const r = n.readiness = {status: "not_applicable", blockerIds: [], attentionIds: [], reasons: []};
    if (n.scope === "primary" && !terminal(n)) {
      if (!isComplete) r.reasons.push("incomplete_data");
      if (!known(n.issue.state.type)) r.reasons.push("unknown_state");
      for (const e of incoming.get(n.id)) {
        const blocker = nodes.get(e.source), type = blocker.issue?.state.type;
        if (type === "completed") continue;
        if (known(type)) r.blockerIds.push(blocker.id);
        else {
          r.attentionIds.push(blocker.id);
          r.reasons.push(!blocker.issue ? "unavailable_blocker" : type === "canceled" ? "canceled_blocker" : "unknown_blocker");
        }
      }
      r.blockerIds = sorted(r.blockerIds); r.attentionIds = sorted(r.attentionIds); r.reasons = sorted(r.reasons);
      r.status = r.attentionIds.length ? "attention" : r.blockerIds.length ? "blocked" : r.reasons.length ? "unknown" : "clear";
    }
    const state = n.issue?.state, mapping = review.stateIdsByTeam?.[n.issue?.teamId];
    n.displayStatus = !state ? "unknown" : state.type === "completed" ? "done" : state.type === "canceled" ? "canceled" :
      state.type === "started" ? ((mapping ? mapping.includes(state.id) : state.name === "In Review") ? "review" : "in_progress") :
      known(state.type) && n.scope === "primary" ? ({clear: "startable", blocked: "blocked", attention: "attention"}[r.status] || "unknown") : "unknown";
  }
  // Iterative Kosaraju, then a linear-time longest-path pass. Context never
  // establishes primary cycles and completed/cancelled nodes never bridge chains.
  const primary = graph.nodes.filter(n => n.scope === "primary");
  const seen = new Set(), order = [];
  for (const root of primary) {
    if (seen.has(root.id)) continue;
    seen.add(root.id);
    const stack = [{id: root.id, next: 0}];
    while (stack.length) {
      const frame = stack.at(-1), arcs = outgoing.get(frame.id);
      if (frame.next === arcs.length) { order.push(frame.id); stack.pop(); continue; }
      const id = arcs[frame.next++].target;
      if (nodes.get(id).scope === "primary" && !seen.has(id)) { seen.add(id); stack.push({id, next: 0}); }
    }
  }
  const components = [], component = new Map();
  for (const root of order.reverse()) {
    if (component.has(root)) continue;
    const part = {nodeIds: [], edgeIds: []}, stack = [root];
    component.set(root, part); components.push(part);
    while (stack.length) {
      const id = stack.pop(); part.nodeIds.push(id);
      for (const e of incoming.get(id)) if (nodes.get(e.source).scope === "primary" && !component.has(e.source)) {
        component.set(e.source, part); stack.push(e.source);
      }
    }
    part.nodeIds.sort();
  }
  for (const e of graph.edges) if (component.has(e.source) && component.get(e.source) === component.get(e.target)) component.get(e.source).edgeIds.push(e.id);
  graph.cycles = components.filter(c => c.nodeIds.length > 1 || c.edgeIds.length).sort((a, b) => a.nodeIds[0] < b.nodeIds[0] ? -1 : 1);
  const chain = graph.longestChain = {status: "disabled", reason: "", length: 0, nodeIds: [], edgeIds: []};
  if (!isComplete) { chain.reason = "incomplete"; return; }
  if (graph.cycles.length) { chain.reason = "cyclic"; return; }
  const eligible = new Set(primary.filter(n => !terminal(n)).map(n => n.id));
  const prefix = new Map(), suffix = new Map(), indegree = new Map(), queue = [];
  for (const id of eligible) {
    prefix.set(id, 1); suffix.set(id, 1);
    indegree.set(id, incoming.get(id).filter(e => eligible.has(e.source)).length);
    if (!indegree.get(id)) queue.push(id);
  }
  for (let i = 0; i < queue.length; i++) {
    const id = queue[i]; chain.length = Math.max(chain.length, prefix.get(id));
    for (const e of outgoing.get(id)) if (eligible.has(e.target)) {
      prefix.set(e.target, Math.max(prefix.get(e.target), prefix.get(id) + 1));
      indegree.set(e.target, indegree.get(e.target) - 1);
      if (!indegree.get(e.target)) queue.push(e.target);
    }
  }
  if (!queue.length) { chain.status = "empty"; return; }
  for (const id of queue.reverse()) for (const e of outgoing.get(id)) if (eligible.has(e.target)) suffix.set(id, Math.max(suffix.get(id), suffix.get(e.target) + 1));
  chain.status = "available";
  chain.nodeIds = [...eligible].filter(id => prefix.get(id) + suffix.get(id) - 1 === chain.length).sort();
  chain.edgeIds = graph.edges.filter(e => eligible.has(e.source) && eligible.has(e.target) && prefix.get(e.source) + suffix.get(e.target) === chain.length).map(e => e.id);
}
