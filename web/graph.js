const $ = id => document.getElementById(id);
const ns = "http://www.w3.org/2000/svg";
const labels = {done: "Done", canceled: "Cancelled", review: "In review", in_progress: "In progress",
  startable: "Ready", blocked: "Blocked", attention: "Needs attention", unknown: "Unknown"};
const colours = {muted: "#6e7681", incoming: "#f85149", outgoing: "#58a6ff", chain: "#d29922", cycle: "#db61a2"};
// A stable ID-based colour does not change when milestones are filtered/reordered.
export function milestoneColour(id) {
  if (id == null) return "#8b949e";
  let hash = 0;
  for (const char of id) hash = ((hash * 31) + char.codePointAt(0)) >>> 0;
  hash = Math.imul(hash ^ (hash >>> 16), 0x45d9f3b);
  hash = Math.imul(hash ^ (hash >>> 16), 0x45d9f3b);
  return `hsl(${(hash >>> 0) % 360} 65% 68%)`;
}
const text = (tag, value, className) => {
  const el = document.createElement(tag); el.textContent = value;
  if (className) el.className = className;
  return el;
};
function svg(tag, attrs) {
  const el = document.createElementNS(ns, tag);
  for (const [key, value] of Object.entries(attrs)) el.setAttribute(key, value);
  return el;
}
export function milestoneName(id, milestones) {
  return id == null ? "No milestone" : milestones.find(m => m.id === id)?.name || `Name unavailable (${id})`;
}
const iconPaths = {
  queued: '<circle cx="8" cy="8" r="5.7"/>',
  done: '<path d="m3 8 3 3 7-7"/>',
  in_progress: '<circle cx="8" cy="8" r="5.7"/><path d="M8 2.3a5.7 5.7 0 0 1 0 11.4Z" fill="currentColor" stroke="none"/>',
  blocked: '<rect x="3" y="7" width="10" height="7" rx="1.5"/><path d="M5 7V5a3 3 0 0 1 6 0v2M8 10v1"/>',
  startable: '<path d="M2 8h11M8 3l5 5-5 5"/>',
  attention: '<path d="M8 2 15 14H1Z M8 6v4M8 12h.01"/>',
  unknown: '<circle cx="8" cy="8" r="6"/><path d="M6 6a2 2 0 1 1 3 1.7c-1 .5-1 1-1 1.3M8 11.5h.01"/>',
  canceled: '<circle cx="8" cy="8" r="6"/><path d="m4 12 8-8"/>',
  review: '<path d="M1 8s2.5-4.5 7-4.5 7 4.5 7 4.5-2.5 4.5-7 4.5S1 8 1 8Z"/><circle cx="8" cy="8" r="2"/>',
  context: '<path d="M9 2h5v5M14 2 7 9M6 3H2v11h11v-4"/>',
};
export function stateIcon(state) {
  const icon = svg("svg", {viewBox: "0 0 16 16", class: "state-icon", "aria-hidden": "true", focusable: "false"});
  // Only fixed, local icon paths enter this markup. Linear values use textContent.
  icon.innerHTML = iconPaths[state] || iconPaths.unknown;
  return icon;
}
function valueLine(label, icon, tone = icon) {
  const line = text("span", "", `card-value ${tone}`);
  line.append(stateIcon(icon), text("span", label));
  return line;
}
function field(label, className, values) {
  const el = text("span", "", className);
  el.append(text("span", label, "card-field-label"), ...values);
  return el;
}
function cardContent(node, milestones, cycle) {
  const state = node.issue?.state, readiness = node.readiness;
  const queued = ["triage", "backlog", "unstarted"].includes(state?.type);
  const workflow = state?.type === "completed" ? "done" : state?.type === "canceled" ? "canceled" :
    state?.type === "started" ? (node.displayStatus === "review" ? "review" : "in_progress") : queued ? "queued" : "unknown";
  const flowLabel = state?.name || "Workflow unknown";
  const dependencies = [];
  const dependencyLabels = [];
  const add = (label, icon, tone) => { dependencies.push(valueLine(label, icon, tone)); dependencyLabels.push(label); };
  if (node.scope !== "primary") add("Not assessed", "context", "unknown");
  else if (["done", "canceled"].includes(workflow)) add("Not applicable", workflow, "unknown");
  else {
    const count = readiness.blockerIds.length;
    const incomplete = readiness.reasons.includes("incomplete_data");
    if (count) add(incomplete ? `Blocked · ${count} known blocker${count === 1 ? "" : "s"}` : `Blocked · ${count}`, "blocked");
    if (readiness.status === "attention" || readiness.attentionIds?.length) add("Needs attention", "attention");
    else if (!count) {
      if (readiness.status === "clear" && workflow !== "unknown" && !readiness.reasons.length) add("Clear", "startable");
      else add("Unknown", "unknown");
    }
    if (incomplete) add("Incomplete data", "unknown");
    for (const reason of readiness.reasons) {
      if (!["incomplete_data", "unknown_state", "canceled_blocker", "unknown_blocker", "unavailable_blocker"].includes(reason)) add(reason, "unknown");
    }
  }
  let stripe = Object.hasOwn(labels, node.displayStatus) ? node.displayStatus : "unknown";
  // A fallback must never turn unknown workflow or unassessed evidence green.
  if (stripe === "startable" && (!queued || node.scope !== "primary" || readiness.status !== "clear" || readiness.reasons.length)) stripe = "unknown";
  const card = text("button", "", `card ${stripe} ${node.scope === "primary" ? "primary" : "context"}`);
  card.type = "button";
  const identifier = node.issue?.identifier || "Unavailable issue", title = node.issue?.title || "Known endpoint cannot be read";
  card.append(text("strong", identifier), text("span", title, "title"));
  const footer = text("span", "", "card-footer");
  const milestone = node.issue ? milestoneName(node.issue.milestoneId, milestones) : "Milestone unknown";
  const marker = text("span", "", "milestone-marker");
  marker.style.setProperty("--milestone", milestoneColour(node.issue?.milestoneId));
  marker.setAttribute("aria-hidden", "true");
  footer.append(marker, text("span", milestone)); card.append(footer);
  const tags = [];
  if (node.scope !== "primary") tags.push(node.scope === "context" ? "External context" : "Unavailable");
  if (cycle) tags.push(`Cycle ${cycle}`);
  if (tags.length) card.append(text("small", tags.join(" · "), "card-badges"));
  const flow = [valueLine(flowLabel, workflow, workflow === "queued" ? "unknown" : workflow)];
  const unknownType = workflow === "unknown" && state ? `Unknown type · ${state.type || "not supplied"}` : "";
  if (unknownType) flow.push(text("span", unknownType, "card-note"));
  const pair = text("span", "", "card-fields");
  pair.append(field("Workflow", "card-workflow", flow), field("Dependencies", "card-dependencies", dependencies));
  card.append(pair);
  card.title = `${identifier} · ${title}. Workflow: ${flowLabel}${unknownType ? ` (${unknownType})` : ""}. Dependencies: ${dependencyLabels.join("; ")}. Milestone: ${milestone}${tags.length ? `. ${tags.join(" · ")}` : ""}`;
  card.setAttribute("aria-label", card.title);
  card.classList.toggle("in-cycle", Boolean(cycle));
  return card;
}
// Round the routed corners without changing the endpoints or the route's order.
// In particular, back edges and self loops must still point to the stored target.
function curve(points) {
  let d = `M ${points[0].x} ${points[0].y}`;
  for (let i = 1; i < points.length - 1; i++) {
    const a = points[i - 1], b = points[i], c = points[i + 1];
    const before = Math.hypot(b.x - a.x, b.y - a.y), after = Math.hypot(c.x - b.x, c.y - b.y);
    const r = Math.min(22, before / 2, after / 2);
    if (!r) { d += ` L ${b.x} ${b.y}`; continue; }
    d += ` L ${b.x + (a.x - b.x) * r / before} ${b.y + (a.y - b.y) * r / before}`;
    d += ` Q ${b.x} ${b.y} ${b.x + (c.x - b.x) * r / after} ${b.y + (c.y - b.y) * r / after}`;
  }
  const last = points.at(-1);
  return `${d} L ${last.x} ${last.y}`;
}

class DependencyMap {
  constructor(root) {
    this.root = root; this.generation = 0; this.cards = new Map(); this.paths = new Map();
    this.positions = new Map(); this.zoom = 1; this.x = 0; this.y = 0;
    this.layoutState = "empty"; this.query = ""; this.matchIndex = 0;
    $("fit-map").onclick = () => this.fit();
    $("zoom-in").onclick = () => this.zoomAt(this.zoom * 1.25);
    $("zoom-out").onclick = () => this.zoomAt(this.zoom / 1.25);
    $("previous-match").onclick = () => this.moveMatch(-1);
    $("next-match").onclick = () => this.moveMatch(1);
    $("chain-toggle").onchange = () => this.highlight();
    $("cancel-layout").onclick = () => {
      this.stop(); this.feedback("cancelled", "Layout cancelled. No issues were omitted; retry to display this snapshot.");
      $("retry-layout").focus();
    };
    $("retry-layout").onclick = () => this.start();
    $("search").addEventListener("keydown", event => {
      if (!this.state?.query.trim() || !this.state.matchingIds.length) return;
      if (event.key === "Enter") { event.preventDefault(); this.selectIssue(this.state.matchingIds[this.matchIndex]); }
      if (event.key === "ArrowDown" || event.key === "ArrowUp") { event.preventDefault(); this.moveMatch(event.key === "ArrowDown" ? 1 : -1); }
    });
    root.addEventListener("wheel", event => {
      if (!this.layout) return;
      event.preventDefault();
      const box = root.getBoundingClientRect();
      this.zoomAt(this.zoom * Math.exp(-Math.max(-120, Math.min(120, event.deltaY)) * .0025), event.clientX - box.left, event.clientY - box.top);
    }, {passive: false});
    root.addEventListener("pointerdown", event => {
      if (!this.layout || event.button !== 0 || event.target.closest("button")) return;
      root.focus({preventScroll: true});
      this.drag = {id: event.pointerId, x: event.clientX, y: event.clientY};
      root.setPointerCapture(event.pointerId); root.classList.add("panning");
    });
    root.addEventListener("pointermove", event => {
      if (this.drag?.id !== event.pointerId) return;
      this.x += event.clientX - this.drag.x; this.y += event.clientY - this.drag.y;
      this.drag.x = event.clientX; this.drag.y = event.clientY; this.transform();
    });
    const release = () => { this.drag = null; root.classList.remove("panning"); };
    root.addEventListener("pointerup", release); root.addEventListener("pointercancel", release);
    root.addEventListener("lostpointercapture", release);
    root.addEventListener("keydown", event => {
      if (event.target !== root || !this.layout) return;
      const delta = {ArrowLeft: [80, 0], ArrowRight: [-80, 0], ArrowUp: [0, 80], ArrowDown: [0, -80]}[event.key];
      if (delta) { event.preventDefault(); this.x += delta[0]; this.y += delta[1]; this.transform(); }
      if (["+", "=", "-", "Home"].includes(event.key)) {
        event.preventDefault();
        if (event.key === "Home") this.fit();
        else this.zoomAt(this.zoom * (event.key === "-" ? .8 : 1.25));
      }
    });
    root.addEventListener("focusout", () => {
      queueMicrotask(() => {
        this.focused = root.contains(document.activeElement) ? document.activeElement.dataset.issueId : null;
        this.highlight();
      });
    });
    this.size = {width: root.clientWidth, height: root.clientHeight};
    new ResizeObserver(() => {
      const next = {width: root.clientWidth, height: root.clientHeight};
      if (this.layout) {
        this.x += (next.width - this.size.width) / 2; this.y += (next.height - this.size.height) / 2;
        this.transform();
      }
      this.size = next;
    }).observe(root);
  }
  update(state, selectIssue, prompt) {
    this.state = state; this.selectIssue = selectIssue;
    // The shell passes its live state. Retain scalar comparisons separately.
    this.pin = state.pinnedIssueId;
    const changedQuery = this.query !== state.query; this.query = state.query;
    if (changedQuery) this.matchIndex = 0;
    this.matchIndex = Math.min(this.matchIndex, Math.max(0, state.matchingIds.length - 1));
    if (this.snapshot !== state.snapshot || this.milestones !== state.milestones) {
      this.snapshot = state.snapshot;
      this.milestones = state.milestones;
      this.cycleNodes = new Map(); this.cycleEdges = new Map();
      state.snapshot?.cycles.forEach((cycle, i) => {
        cycle.nodeIds.forEach(id => this.cycleNodes.set(id, i + 1));
        cycle.edgeIds.forEach(id => this.cycleEdges.set(id, i + 1));
      });
      this.chainNodes = new Set(state.snapshot?.longestChain.nodeIds);
      this.chainEdges = new Set(state.snapshot?.longestChain.edgeIds);
      if (!state.snapshot?.nodes.length) {
        this.stop(); this.layout = null; this.geometryKey = null;
        this.cards.clear(); this.paths.clear(); this.positions.clear(); this.hovered = null; this.focused = null;
        this.root.replaceChildren(text("p", prompt || (state.snapshot ? "No issues match this scope." : state.message)));
        this.feedback("empty", "");
      } else {
        // Measure the same content/CSS used in the map before routing edges.
        // Batch writes then reads so long titles and evidence wrap without a
        // per-card layout flush or a guessed fixed height.
        const measure = text("div", "", "graph card-measure");
        measure.setAttribute("aria-hidden", "true"); measure.inert = true;
        this.templates = new Map(state.snapshot.nodes.map(node => [node.id, cardContent(node, state.milestones, this.cycleNodes.get(node.id))]));
        measure.append(...this.templates.values()); this.root.append(measure);
        this.nodes = state.snapshot.nodes.map(node => ({id: node.id, width: 284,
          height: Math.ceil(this.templates.get(node.id).getBoundingClientRect().height),
          displayStatus: node.displayStatus, group: node.issue?.milestoneId ?? ""}));
        measure.remove();
        const key = JSON.stringify([state.snapshot.selection, this.nodes, state.snapshot.edges.map(e => [e.id, e.source, e.target])]);
        if (key !== this.geometryKey) {
          const scope = JSON.stringify(state.snapshot.selection);
          this.keepView = this.scope === scope && Boolean(this.layout); this.scope = scope;
          this.geometryKey = key; this.start({fromArrival: true});
        } else if (this.layout) this.draw();
      }
    } else if (!state.snapshot) {
      this.root.replaceChildren(text("p", state.phase === "loading" ? state.message : prompt || state.message));
    }
    this.controls();
    if (changedQuery && state.matchingIds.length) this.centre(state.matchingIds[this.matchIndex]);
    this.highlight();
    // Keep API loading and layout activity independent: cancellation of one
    // operation must not silently cancel or restart the other.
    this.root.setAttribute("aria-busy", String(state.phase === "loading" || this.layoutState === "loading"));
  }
  stop() {
    this.generation++; this.worker?.terminate(); this.worker = null;
    clearInterval(this.progressTimer);
  }
  feedback(state, message) {
    this.layoutState = state; this.root.dataset.layoutState = state;
    $("layout-status").textContent = message;
    $("cancel-layout").hidden = state !== "loading";
    $("retry-layout").hidden = !["error", "cancelled"].includes(state);
    this.root.setAttribute("aria-busy", String(state === "loading" || this.state.phase === "loading"));
    this.controls();
  }
  start({fromArrival = false, fitAll = false} = {}) {
    this.stop();
    const generation = this.generation;
    this.layout = null; this.canvas = null; this.cards.clear(); this.paths.clear(); this.positions.clear();
    this.hovered = null; this.focused = null;
    delete this.root.dataset.layoutMs; delete this.root.dataset.readyMs;
    this.root.replaceChildren(text("p", "Arranging every issue. You can cancel layout or change the scope."));
    this.started = fromArrival ? this.state.snapshotReceivedAt ?? performance.now() : performance.now();
    this.stage = "Loading layout engine";
    // Measure the usable map without temporary progress controls, which wrap
    // the feedback bar and otherwise make every Fit look like a resize.
    $("layout-status").textContent = "";
    $("cancel-layout").hidden = true; $("retry-layout").hidden = true;
    this.controls();
    this.layoutViewport = {width: this.root.clientWidth, height: this.root.clientHeight};
    const progress = () => {
      $("layout-status").textContent = `${this.stage} · ${this.nodes.length} cards / ${this.snapshot.edges.length} edges · ${((performance.now() - this.started) / 1000).toFixed(1)}s`;
    };
    this.feedback("loading", "Preparing layout…"); progress();
    this.progressTimer = setInterval(progress, 500);
    try {
      const worker = this.worker = new Worker(new URL("./layout-worker.js", import.meta.url));
      const fail = () => {
        if (generation !== this.generation) return;
        this.stop(); this.feedback("error", "Layout failed. No issues were omitted. Retry layout or choose a smaller scope.");
      };
      worker.onerror = event => { event.preventDefault(); fail(); }; worker.onmessageerror = fail;
      worker.onmessage = ({data}) => {
        if (generation !== this.generation || data.generation !== generation) return;
        if (data.stage) { this.stage = data.stage; progress(); return; }
        if (data.error) { fail(); return; }
        this.stop(); this.layout = data.result;
        this.root.dataset.layoutMs = data.result.layoutMs.toFixed(1);
        $("layout-status").textContent = ""; $("cancel-layout").hidden = true;
        this.draw();
        if (!this.keepView) this.fit(true);
        else this.transform();
        // An explicit Fit must survive asynchronous repacking even when a
        // search is active. Later search navigation still centres its result.
        if (!fitAll && this.state.query.trim() && this.state.matchingIds.length) this.centre(this.state.matchingIds[this.matchIndex]);
        // Include worker startup, routing, DOM insertion and the first paint
        // opportunity in the end-to-end metric (separate from worker layout).
        const completed = this.generation;
        requestAnimationFrame(() => requestAnimationFrame(() => {
          if (completed !== this.generation || !this.layout) return;
          const ms = performance.now() - this.started;
          this.root.dataset.readyMs = ms.toFixed(1);
          this.feedback("ready", "");
          this.root.dispatchEvent(new CustomEvent("ldm:layout", {detail: {layoutMs: data.result.layoutMs, readyMs: ms, nodes: this.nodes.length, edges: this.snapshot.edges.length}}));
        }));
      };
      worker.postMessage({generation, viewport: this.layoutViewport, nodes: this.nodes, edges: this.snapshot.edges.map(({id, source, target}) => ({id, source, target}))});
    } catch {
      this.stop(); this.feedback("error", "The local layout worker could not start. Retry layout; no issues were omitted.");
    }
  }
  draw() {
    const focused = this.root.contains(document.activeElement) ? document.activeElement.dataset.issueId : null;
    this.cards.clear(); this.paths.clear(); this.positions = new Map(this.layout.nodes.map(n => [n.id, n]));
    const canvas = text("div", "", "graph"); this.canvas = canvas;
    canvas.style.width = `${this.layout.width}px`; canvas.style.height = `${this.layout.height}px`;
    const lines = svg("svg", {width: this.layout.width, height: this.layout.height, "aria-hidden": "true"});
    const defs = svg("defs", {});
    for (const [name, fill] of Object.entries(colours)) {
      const marker = svg("marker", {id: `arrow-${name}`, viewBox: "0 0 10 10", refX: 10, refY: 5,
        markerWidth: 9, markerHeight: 9, markerUnits: "userSpaceOnUse", orient: "auto"});
      marker.append(svg("path", {d: "M 0 0 L 10 5 L 0 10 z", fill})); defs.append(marker);
    }
    lines.append(defs);
    for (const edge of this.layout.edges) {
      const path = svg("path", {d: curve(edge.points), class: "edge", "data-edge-id": edge.id,
        "data-source": edge.source, "data-target": edge.target});
      const title = svg("title", {}); title.textContent = `${edge.source} blocks ${edge.target}${this.cycleEdges.has(edge.id) ? ` · Cycle ${this.cycleEdges.get(edge.id)}` : ""}`;
      path.append(title); lines.append(path); this.paths.set(edge.id, path);
    }
    canvas.append(lines);
    for (const node of this.snapshot.nodes) {
      const position = this.positions.get(node.id);
      const card = this.templates.get(node.id).cloneNode(true);
      card.type = "button"; card.id = `issue-${node.id}`; card.dataset.issueId = node.id;
      card.style.left = `${position.x - position.width / 2}px`; card.style.top = `${position.y - position.height / 2}px`;
      card.style.width = `${position.width}px`; card.style.height = `${position.height}px`;
      // Layout and keyboard panning can move cards beneath a stationary pointer.
      // Only actual pointer movement should replace keyboard focus highlights.
      card.addEventListener("pointermove", event => {
        if (event.pointerType !== "touch" && this.hovered !== node.id) { this.hovered = node.id; this.highlight(); }
      });
      card.addEventListener("pointerleave", () => { this.hovered = null; this.highlight(); });
      let pointerFocus = false;
      card.addEventListener("pointerdown", event => {
        if (event.button !== 0) return;
        // Native focus can scroll a clipped card, and ensureVisible can pan/zoom
        // it away from the pointer before mouseup. Keep the click target still.
        event.preventDefault();
        pointerFocus = true;
        try { card.focus({preventScroll: true}); }
        finally { pointerFocus = false; }
      });
      card.addEventListener("focus", () => {
        this.hovered = null;
        this.focused = node.id;
        if (!pointerFocus) this.ensureVisible(node.id);
        this.highlight();
      });
      card.addEventListener("click", event => this.selectIssue(node.id, {focusDetails: event.detail === 0}));
      this.cards.set(node.id, card); canvas.append(card);
    }
    this.searchNotice = text("p", "No issues match your search. Try an identifier or another title.", "search-empty");
    this.root.replaceChildren(canvas, this.searchNotice); this.transform(); this.highlight();
    if (focused) this.cards.get(focused)?.focus({preventScroll: true});
  }
  controls() {
    for (const id of ["fit-map", "zoom-in", "zoom-out"]) $(id).disabled = !this.layout;
    for (const id of ["previous-match", "next-match"]) $(id).disabled = !this.layout || !this.state.query.trim() || !this.state.matchingIds.length;
    const match = this.snapshot?.nodes.find(n => n.id === this.state.matchingIds[this.matchIndex]);
    $("match-position").textContent = this.state.query.trim() && match ? `Result ${this.matchIndex + 1} of ${this.state.matchingIds.length} · ${match.issue?.identifier || "Unavailable issue"} · Enter opens details` : "";
    const chain = this.snapshot?.longestChain;
    $("chain-toggle").disabled = chain?.status !== "available";
    if (chain?.status !== "available") $("chain-toggle").checked = false;
    const reasons = {cyclic: "Dependency cycles prevent a longest-chain calculation.", incomplete: "Dependency data is incomplete."};
    $("chain-reason").textContent = !chain ? "Choose a scope to load analysis." : chain.status === "available" ?
      `${chain.length} issues deep · All tied longest chains · Structural depth, not duration${this.state.stale ? " · Stale analysis" : ""}` :
      chain.status === "empty" ? "No unfinished selected issues to analyse." : `Unavailable: ${reasons[chain.reason] || chain.reason || "Analysis not supplied."}`;
    const cycles = this.snapshot?.cycles.length || 0;
    $("cycle-summary").textContent = cycles ? `${cycles} dependency cycle${cycles === 1 ? "" : "s"} · Pink connectors and numbered card labels; arrows retain their original direction.` : "";
  }
  moveMatch(delta) {
    const ids = this.state.matchingIds;
    if (!ids.length) return;
    this.matchIndex = (this.matchIndex + delta + ids.length) % ids.length;
    this.centre(ids[this.matchIndex]); this.controls(); this.highlight();
  }
  highlight() {
    if (!this.snapshot) return;
    const active = this.hovered || this.focused || this.state.pinnedIssueId;
    const neighbours = new Set(active ? [active] : []);
    const chain = $("chain-toggle").checked && this.snapshot.longestChain.status === "available";
    for (const edge of this.snapshot.edges) {
      const path = this.paths.get(edge.id); if (!path) continue;
      const incoming = active && edge.target === active, outgoing = active && edge.source === active;
      if (incoming) neighbours.add(edge.source);
      if (outgoing) neighbours.add(edge.target);
      const kind = incoming ? "incoming" : outgoing ? "outgoing" : chain && this.chainEdges.has(edge.id) ? "chain" : this.cycleEdges.has(edge.id) ? "cycle" : "muted";
      path.dataset.highlight = kind;
      path.setAttribute("marker-end", `url(#arrow-${kind})`);

    }
    const matches = new Set(this.state.matchingIds), searching = Boolean(this.state.query.trim());
    for (const [id, card] of this.cards) {
      card.classList.toggle("dimmed", searching && !matches.has(id));
      card.classList.toggle("search-match", searching && matches.has(id));
      card.classList.toggle("chain", chain && this.chainNodes.has(id));
      card.classList.toggle("active", id === active);
      card.setAttribute("aria-pressed", String(id === this.state.pinnedIssueId));
    }
    if (this.searchNotice) this.searchNotice.hidden = !searching || matches.size > 0;
  }
  transform() {
    if (this.canvas) this.canvas.style.transform = `translate(${this.x}px, ${this.y}px) scale(${this.zoom})`;
    $("zoom-level").value = `${Math.round(this.zoom * 100)}%`;
    this.root.dataset.zoom = String(this.zoom);
    // Focus scrolling must not move the clipped viewport in addition to pan.
    this.root.scrollLeft = 0; this.root.scrollTop = 0;
  }
  fit(initial = false) {
    if (!this.layout) return;
    if (!initial && (this.layoutViewport.width !== this.root.clientWidth || this.layoutViewport.height !== this.root.clientHeight)) {
      this.keepView = false; this.start({fitAll: true}); return;
    }
    // The ResizeObserver may still hold the loading/previous viewport size.
    // Fitting already centres the new size; do not apply that resize twice.
    this.size = {width: this.root.clientWidth, height: this.root.clientHeight};
    this.zoom = Math.min(1, Math.max(1, this.root.clientWidth - 32) / this.layout.width,
      Math.max(1, this.root.clientHeight - 32) / this.layout.height);
    this.x = (this.root.clientWidth - this.layout.width * this.zoom) / 2;
    this.y = (this.root.clientHeight - this.layout.height * this.zoom) / 2;
    this.transform();
  }
  zoomAt(zoom, x = this.root.clientWidth / 2, y = this.root.clientHeight / 2) {
    if (!this.layout) return;
    zoom = Math.max(.02, Math.min(2.5, zoom));
    this.x = x - (x - this.x) * zoom / this.zoom;
    this.y = y - (y - this.y) * zoom / this.zoom;
    this.zoom = zoom; this.transform();
  }
  centre(id, readable = true) {
    const point = this.positions.get(id); if (!point) return;
    if (readable) this.zoom = Math.max(.9, this.zoom);
    this.x = this.root.clientWidth / 2 - point.x * this.zoom;
    this.y = this.root.clientHeight / 2 - point.y * this.zoom;
    this.transform();
  }
  ensureVisible(id) {
    const point = this.positions.get(id); if (!point) return;
    const x = this.x + point.x * this.zoom, y = this.y + point.y * this.zoom;
    if (this.zoom < .7 || x < point.width * this.zoom / 2 + 10 || x > this.root.clientWidth - point.width * this.zoom / 2 - 10 ||
        y < point.height * this.zoom / 2 + 10 || y > this.root.clientHeight - point.height * this.zoom / 2 - 10) this.centre(id);
    else this.transform();
  }
}

let renderer;
export function renderMap(root, state, selectIssue, prompt) {
  renderer ||= new DependencyMap(root);
  renderer.update(state, selectIssue, prompt);
}
