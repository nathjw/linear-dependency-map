"use strict";
// F0 preview only: recorded coordinates and outputs, no graph algorithm.
const $ = (id) => document.getElementById(id);
const ns = "http://www.w3.org/2000/svg";
const svgElement = (name, attrs) => {
  const el = document.createElementNS(ns, name);
  for (const [key, value] of Object.entries(attrs)) el.setAttribute(key, value);
  return el;
};
async function json(url, options) {
  const response = await fetch(url, options);
  const body = await response.json();
  if (!response.ok) throw new Error(body.error?.message || "Unable to load fixture.");
  return body;
}
function render(map, positions) {
  const edges = $("edges"), nodes = $("nodes");
  edges.replaceChildren(); nodes.replaceChildren();
  const width = Math.max(720, ...Object.values(positions).map(p => p.x + 190));
  const height = Math.max(160, ...Object.values(positions).map(p => p.y + 100));
  $("graph").style.width = `${width}px`; $("graph").style.height = `${height}px`;
  edges.setAttribute("viewBox", `0 0 ${width} ${height}`);
  const defs = svgElement("defs", {});
  const marker = svgElement("marker", {id:"arrow", viewBox:"0 0 10 10", refX:"9", refY:"5", markerWidth:"6", markerHeight:"6", orient:"auto-start-reverse"});
  marker.append(svgElement("path", {d:"M 0 0 L 10 5 L 0 10 z", class:"arrow"}));
  defs.append(marker); edges.append(defs);
  for (const edge of map.edges) {
    const a = positions[edge.source], b = positions[edge.target];
    if (!a || !b) continue;
    const x1 = a.x + 78, y1 = a.y + 66, x2 = b.x + 78, y2 = b.y;
    const bend = Math.max(30, Math.abs(y2-y1)/2);
    edges.append(svgElement("path", {d:`M ${x1} ${y1} C ${x1} ${y1+bend}, ${x2} ${y2-bend}, ${x2} ${y2}`, class:"edge", "marker-end":"url(#arrow)"}));
  }
  const chain = new Set(map.longestChain.nodeIds);
  for (const node of map.nodes) {
    const p = positions[node.id]; if (!p) continue;
    const card = document.createElement("div");
    card.className = `card ${node.displayStatus} ${node.scope}${chain.has(node.id) ? " chain" : ""}`;
    card.style.left = `${p.x}px`; card.style.top = `${p.y}px`;
    const identifier = document.createElement("strong");
    identifier.textContent = node.issue?.identifier || "Unavailable issue";
    const title = document.createElement("span"); title.className = "title";
    title.textContent = node.issue?.title || "Known endpoint cannot be read";
    card.title = `${title.textContent}\n${node.issue?.state.name || "Unavailable"} · ${node.readiness.status}`;
    card.append(identifier,title);
    if (node.scope !== "primary") { const scope = document.createElement("small"); scope.textContent = node.scope; card.append(scope); }
    nodes.append(card);
  }
  $("summary").textContent = `${map.counts.primary} selected · ${map.counts.context} context · ${map.counts.unavailable} unavailable · ${map.edges.length} edges`;
  const complete = Object.values(map.meta.completeness).every(Boolean);
  $("warning").textContent = [!complete ? "Partial data — some dependency evidence is missing." : "", map.meta.stale ? "Stale — showing the last successful snapshot." : "", ...map.meta.warnings.map(w => w.message), map.longestChain.status === "disabled" ? `Longest dependency chain disabled: ${map.longestChain.reason}.` : ""].filter(Boolean).join("\n");
  $("metadata").textContent = `${map.meta.contractVersion} · Fixture timestamp ${map.meta.fetchedAt} · ${complete ? "Complete within fixture visibility" : "Incomplete"} · Demonstration only`;
}
async function start() {
  const demo = await json("/api/v1/demo");
  $("description").textContent = `${demo.name}: ${demo.description}`;
  for (const c of demo.cases) { const option = document.createElement("option"); option.textContent = c.name; $("case").append(option); }
  let generation = 0;
  const load = async () => {
    const current = ++generation, c = demo.cases[$("case").selectedIndex];
    try {
      const map = await json("/api/v1/map", {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify({selection:c.selection,refresh:false})});
      if (current === generation) render(map,c.positions);
    } catch (error) { if (current === generation) $("warning").textContent = error.message; }
  };
  $("case").addEventListener("change",load); await load();
}
start().catch(error => { $("warning").textContent = error.message; });
