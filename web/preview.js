// Transitional C1 view: F0's recorded fixture positions only. C2 can replace this
// renderer without changing selectors/details. Live snapshots use a card list.
const ns = "http://www.w3.org/2000/svg";
const statuses = new Set(["done", "canceled", "review", "in_progress", "startable", "blocked", "attention", "unknown"]);
const el = (tag, text) => { const node = document.createElement(tag); node.textContent = text; return node; };
function svg(tag, attrs) {
  const node = document.createElementNS(ns, tag);
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
  return node;
}
function key(s) { return JSON.stringify([s.teamId, s.projectId, s.milestones.mode, [...s.milestones.ids].sort(), s.milestones.includeNoMilestone]); }
let previousMap, previousDemo, previousQuery;
export function renderPreview(root, state, selectIssue, prompt) {
  if (!state.snapshot) {
    root.replaceChildren(el("p", state.phase === "loading" ? state.message : prompt || state.message || "Issues are unavailable. Retry loading this scope."));
    previousMap = null; return;
  }
  if (previousMap !== state.snapshot || previousDemo !== state.demo || previousQuery !== state.query) {
    const focusedID = root.contains(document.activeElement) ? document.activeElement.id : null;
    previousMap = state.snapshot; previousDemo = state.demo; previousQuery = state.query;
    const map = state.snapshot, positions = state.demo?.cases.find(c => key(c.selection) === key(map.selection))?.positions;
    const positioned = positions && map.nodes.every(n => positions[n.id]) && !state.query;
    const canvas = document.createElement("div"); canvas.className = positioned ? "graph" : "issue-grid";
    if (positioned && map.nodes.length) {
      const width = Math.max(720, ...Object.values(positions).map(p => p.x + 190));
      const height = Math.max(180, ...Object.values(positions).map(p => p.y + 110));
      canvas.style.width = `${width}px`; canvas.style.height = `${height}px`;
      const lines = svg("svg", {viewBox: `0 0 ${width} ${height}`, "aria-hidden": "true"});
      const defs = svg("defs", {}), marker = svg("marker", {id: "arrow", viewBox: "0 0 10 10", refX: "9", refY: "5", markerWidth: "6", markerHeight: "6", orient: "auto"});
      marker.append(svg("path", {d: "M 0 0 L 10 5 L 0 10 z", class: "arrow"})); defs.append(marker); lines.append(defs);
      for (const edge of map.edges) {
        const a = positions[edge.source], b = positions[edge.target];
        if (!a || !b) continue;
        const x1 = a.x + 78, y1 = a.y + 66, x2 = b.x + 78, y2 = b.y, bend = Math.max(30, Math.abs(y2 - y1) / 2);
        lines.append(svg("path", {d: `M ${x1} ${y1} C ${x1} ${y1 + bend}, ${x2} ${y2 - bend}, ${x2} ${y2}`, class: "edge", "marker-end": "url(#arrow)"}));
      }
      canvas.append(lines);
    }
    const matches = new Set(state.matchingIds);
    for (const node of map.nodes.filter(n => matches.has(n.id))) {
      const card = document.createElement("button"); card.type = "button"; card.id = `issue-${node.id}`; card.dataset.issueId = node.id;
      card.className = `card ${statuses.has(node.displayStatus) ? node.displayStatus : "unknown"} ${node.scope === "primary" ? "primary" : "context"}`;
      const identifier = el("strong", node.issue?.identifier || "Unavailable issue");
      const title = el("span", node.issue?.title || "Known endpoint cannot be read"); title.className = "title";
      card.append(identifier, title, el("small", node.issue?.state.name || "Status unknown"));
      if (node.scope !== "primary") card.append(el("small", node.scope === "context" ? "External context" : "Unavailable"));
      card.title = `${identifier.textContent} · ${title.textContent}`;
      if (positioned) { card.style.left = `${positions[node.id].x}px`; card.style.top = `${positions[node.id].y}px`; }
      card.addEventListener("click", () => selectIssue(node.id)); canvas.append(card);
    }
    root.replaceChildren(canvas);
    if (!map.nodes.length || !matches.size) root.append(el("p", !map.nodes.length ? "No issues match this scope." : "No issues match your search. Try an identifier or another title."));
    document.getElementById("map-help").textContent = positioned ?
      "Arrows run from blocker → blocked issue. Recorded fixture layout. Select a card for details; Escape closes them." :
      "Issue list · Select a card for details; Escape closes them.";
    if (focusedID) (document.getElementById(focusedID) || root).focus();
  }
  for (const card of root.querySelectorAll("[data-issue-id]")) card.setAttribute("aria-pressed", String(card.dataset.issueId === state.pinnedIssueId));
}
