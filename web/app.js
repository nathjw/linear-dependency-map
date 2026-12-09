import { renderMap, milestoneColour, milestoneName, stateIcon } from "./graph.js";
import { SnapshotCache } from "./snapshot.js";

const VERSION = "ldm.v1";
const $ = (id) => document.getElementById(id);
const copy = (value) => structuredClone(value);
const emptyMilestones = () => ({mode: "explicit", ids: [], includeNoMilestone: false});
const allMilestones = () => ({mode: "all", ids: [], includeNoMilestone: true});
const visibilityKey = "ldm.visibility.v1";
function readVisibility() {
  try {
    const saved = JSON.parse(localStorage.getItem(visibilityKey));
    return {showContext: saved?.showContext === true, showCanceled: saved?.showCanceled === true};
  } catch { return {showContext: false, showCanceled: false}; }
}
const viewKey = "ldm.view.v1";
function readView() {
  try { return {focusView: JSON.parse(localStorage.getItem(viewKey))?.focusView !== false}; }
  catch { return {focusView: true}; }
}
const state = {
  scopeCollapsed: false, projectQuery: "", teams: [], projects: [], milestones: [], teamId: "", projectId: "", milestoneSelection: emptyMilestones(),
  teamsReady: false, projectsReady: false, milestonesReady: false, selection: null,
  snapshot: null, snapshotReceivedAt: null, pinnedIssueId: null, query: "", matchingIds: [],
  visibility: readVisibility(), view: readView(), visibleSnapshot: null,
  phase: "loading", pending: "startup", message: "Loading teams and saved preferences…",
  error: "", stale: false, selectorWarnings: {}, restoreNotice: "", preferenceNotice: "",
  identity: null, source: "", demo: null,
};
let generation = 0, active = null, retry = null, preferences = null;
let queuedSave, saving = false, saveRevision = 0, returnFocus = null;
const listeners = new Set();
const mapCache = new SnapshotCache();

function textElement(tag, text, className) {
  const el = document.createElement(tag);
  el.textContent = text;
  if (className) el.className = className;
  return el;
}
function selectionKey(selection) {
  if (!selection) return "";
  const m = selection.milestones;
  return JSON.stringify([selection.teamId, selection.projectId, m.mode, [...m.ids].sort(), m.includeNoMilestone]);
}
function selectedScope() {
  const m = state.milestoneSelection;
  if (!state.teamId || !state.projectId || !state.milestonesReady ||
      (m.mode !== "all" && !m.ids.length && !m.includeNoMilestone)) return null;
  return {teamId: state.teamId, projectId: state.projectId, milestones: copy(m)};
}
function isVisible(node) {
  const canceled = node.displayStatus === "canceled" || node.issue?.state.type === "canceled" ||
    node.issue?.state.name.toLocaleLowerCase() === "duplicate";
  return (state.visibility.showContext || node.scope === "primary") && (state.visibility.showCanceled || !canceled);
}
let displayedSource, displayedOptions;
function updateVisibleSnapshot() {
  const options = JSON.stringify(state.visibility);
  if (displayedSource === state.snapshot && displayedOptions === options) return;
  displayedSource = state.snapshot; displayedOptions = options;
  if (!state.snapshot) { state.visibleSnapshot = null; return; }
  const nodes = state.snapshot.nodes.filter(isVisible), ids = new Set(nodes.map(n => n.id));
  // Visibility changes presentation only. Retain the full dependency evidence
  // and analysis so a hidden blocker can never make an issue look ready.
  state.visibleSnapshot = {...state.snapshot, nodes,
    edges: state.snapshot.edges.filter(e => ids.has(e.source) && ids.has(e.target)),
    counts: {primary: 0, context: 0, unavailable: 0}};
  for (const node of nodes) state.visibleSnapshot.counts[node.scope]++;
}
function changeVisibility(key, checked) {
  state.visibility[key] = checked;
  try { localStorage.setItem(visibilityKey, JSON.stringify(state.visibility)); } catch { /* Current filters still work when storage is blocked. */ }
  emit();
}
function restoreSidebar() {
  const key = "ldm.sidebar.v1";
  let saved;
  try { saved = JSON.parse(localStorage.getItem(key)); } catch { /* Use the default open sections. */ }
  const sections = [...document.querySelectorAll("#details > details")];
  for (const section of sections) {
    if (typeof saved?.[section.id] === "boolean") section.open = saved[section.id];
    section.addEventListener("toggle", () => {
      const values = Object.fromEntries(sections.map(item => [item.id, item.open]));
      try { localStorage.setItem(key, JSON.stringify(values)); } catch { /* Sections still work without storage. */ }
    });
  }
}
function renderStatus() {
  const status = $("status"), message = state.error || state.message || scopePrompt();
  const compact = state.phase === "loading" || (state.phase === "ready" && Boolean(state.message));
  const icon = state.phase === "loading" ? "loading" : state.phase === "ready" ? "done" : "attention";
  status.hidden = !message;
  status.title = message;
  status.dataset.phase = state.phase;
  status.className = state.error ? "notice" : "";
  status.replaceChildren(...(compact || state.error ? [stateIcon(icon)] : []), textElement("span", message, compact ? "sr-only" : ""));
}
function emit() {
  state.selection = selectedScope();
  updateVisibleSnapshot();
  if (!state.visibleSnapshot?.nodes.some(n => n.id === state.pinnedIssueId)) state.pinnedIssueId = null;
  const q = state.query.trim().toLocaleLowerCase();
  state.matchingIds = (state.visibleSnapshot?.nodes || []).filter(n => !q ||
    `${n.issue?.identifier || "Unavailable issue"} ${n.issue?.title || ""}`.toLocaleLowerCase().includes(q)).map(n => n.id);
  render();
  for (const listener of listeners) listener(copy(state));
}
function begin(pending, message, clear = false) {
  active?.controller.abort();
  const job = {id: ++generation, controller: new AbortController()};
  active = job;
  state.pending = pending; state.phase = "loading"; state.message = message; state.error = "";
  if (clear) { state.snapshot = null; state.pinnedIssueId = null; state.stale = false; }
  emit();
  return job;
}
const current = (job) => job.id === generation;
function finish(job, message = "") {
  if (!current(job)) return;
  active = null; state.pending = ""; state.phase = "ready"; state.message = message; emit();
}
function fail(job, error) {
  if (!current(job)) return;
  active = null; state.pending = ""; state.phase = "error"; state.error = error.message;
  state.message = ""; state.stale = Boolean(state.snapshot); emit();
}
function cancel() {
  if (!active) return;
  active.controller.abort(); active = null; generation++;
  state.pending = ""; state.phase = "cancelled"; state.error = "";
  state.message = state.snapshot ? "Refresh cancelled; showing the previous snapshot." : "Loading cancelled. Retry when ready.";
  state.stale = Boolean(state.snapshot); emit(); $("retry").focus();
}
async function json(path, {signal, method = "GET", body, optional = false} = {}) {
  let response, data;
  try {
    response = await fetch(`/api/v1/${path}`, {signal, method, credentials: "same-origin",
      ...(body === undefined ? {} : {headers: {"Content-Type": "application/json"}, body: JSON.stringify(body)})});
    if (optional && response.status === 404) return null;
    data = await response.json();
  } catch (error) {
    if (error.name === "AbortError") throw error;
    throw new Error("Unable to reach the local server. Check that ldm serve is running and retry.");
  }
  if (!response.ok) throw new Error(data?.contractVersion === VERSION && data.error?.message || "Unable to load application data.");
  if (!optional && (data.meta?.contractVersion || data.contractVersion) !== VERSION) {
    throw new Error("Unsupported API contract. Restart with a matching application version.");
  }
  return data;
}
function metaWarnings(meta) {
  const messages = [];
  if (meta.stale) messages.push("Stale data — showing an earlier snapshot.");
  if (!Object.values(meta.completeness).every(Boolean)) messages.push("Partial data — some issues or dependency evidence may be missing.");
  messages.push(...meta.warnings.map(w => w.message));
  return messages;
}
function catalogMeta(key, meta) {
  state.selectorWarnings[key] = metaWarnings(meta);
  state.source = meta.source;
}

// Save whole allowlisted preferences, retaining the review mapping. Serial writes
// prevent an older request from overwriting a newer selection on the server.
function remember(selection) {
  if (!preferences) return;
  queuedSave = {revision: ++saveRevision, value: {...copy(preferences), selection: copy(selection)}};
  void flushPreferences();
}
async function flushPreferences() {
  if (saving) return;
  saving = true;
  while (queuedSave) {
    const item = queuedSave; queuedSave = undefined;
    try {
      await json("preferences", {method: "PUT", body: item.value});
      if (item.revision === saveRevision) state.preferenceNotice = "";
    } catch {
      if (item.revision === saveRevision) state.preferenceNotice = "Could not remember this scope. Your current selection still works; change the scope to retry saving.";
    }
    emit();
  }
  saving = false;
}
function resetProject() {
  state.projectId = ""; state.projectQuery = ""; state.projects = []; state.projectsReady = false;
  resetMilestones(); delete state.selectorWarnings.projects;
}
function resetMilestones() {
  mapCache.clear(); state.scopeCollapsed = false;
  state.milestones = []; state.milestonesReady = false; state.milestoneSelection = emptyMilestones();
  delete state.selectorWarnings.milestones;
}
async function loadProjects(job, saved) {
  state.pending = "projects"; state.message = "Loading projects…"; emit();
  const result = await json(`projects?teamId=${encodeURIComponent(state.teamId)}`, {signal: job.controller.signal});
  if (!current(job)) return;
  state.projects = result.data.filter(p => p.teamIds.includes(state.teamId)); state.projectsReady = true;
  catalogMeta("projects", result.meta);
  if (saved) {
    if (!state.projects.some(p => p.id === saved.projectId)) {
      state.restoreNotice = "Your saved project is deleted or inaccessible for this team. Choose a project.";
      remember(null);
    } else {
      state.projectId = saved.projectId;
      await loadMilestones(job, saved.milestones);
      return;
    }
  }
  finish(job);
}
async function loadMilestones(job, saved) {
  state.pending = "milestones"; state.message = "Loading milestones…"; emit();
  const result = await json(`milestones?projectId=${encodeURIComponent(state.projectId)}`, {signal: job.controller.signal});
  if (!current(job)) return;
  state.milestones = result.data.filter(m => m.projectId === state.projectId).sort((a, b) => (a.sortOrder || 0) - (b.sortOrder || 0)); state.milestonesReady = true;
  catalogMeta("milestones", result.meta);
  if (saved) {
    const valid = saved.mode === "all" || (saved.mode === "explicit" &&
      saved.ids.every(id => state.milestones.some(m => m.id === id)) && (saved.ids.length || saved.includeNoMilestone));
    if (valid) {
      state.milestoneSelection = saved.mode === "all" ? allMilestones() : copy(saved);
      remember(selectedScope());
      await loadMap(false);
      return;
    }
    state.restoreNotice = "Saved milestones are deleted or inaccessible. Choose a milestone scope before loading issues.";
    remember(null);
  }
  finish(job);
}
async function initialize() {
  state.teamId = ""; state.teams = []; state.teamsReady = false; resetProject();
  state.restoreNotice = ""; state.selectorWarnings = {}; preferences = null;
  retry = initialize;
  const job = begin("startup", "Loading teams and saved preferences…", true);
  const options = {signal: job.controller.signal};
  const [teams, prefs, identity] = await Promise.allSettled([
    json("teams", options), json("preferences", options), json("identity", options),
  ]);
  if (!current(job)) return;
  if (teams.status === "rejected") { fail(job, teams.reason); return; }
  state.teams = teams.value.data; state.teamsReady = true; catalogMeta("teams", teams.value.meta);
  if (identity.status === "fulfilled") {
    state.identity = identity.value.data; catalogMeta("identity", identity.value.meta);
  } else {
    state.identity = null; state.selectorWarnings.identity = ["Workspace identity is unavailable."];
  }
  if (prefs.status === "fulfilled") {
    preferences = prefs.value; state.preferenceNotice = "";
  } else {
    state.preferenceNotice = "Saved preferences could not be read. Scope changes will not be saved until you reload, to preserve your settings.";
  }
  const saved = preferences?.selection;
  if (!saved) { finish(job); return; }
  if (!state.teams.some(t => t.id === saved.teamId)) {
    state.restoreNotice = "Your saved team is deleted or inaccessible. Choose an available team.";
    remember(null); finish(job); return;
  }
  state.teamId = saved.teamId;
  // A retry validates the saved scope from the start; newer user changes replace it.
  try { await loadProjects(job, saved); } catch (error) { fail(job, error); }
}
async function changeTeam(teamId) {
  state.teamId = teamId; resetProject(); state.restoreNotice = ""; remember(null);
  retry = () => changeTeam(state.teamId);
  const job = begin("projects", "Loading projects…", true);
  if (!teamId) { finish(job); return; }
  try { await loadProjects(job); } catch (error) { fail(job, error); }
}
async function changeProject(projectId) {
  state.projectId = projectId; resetMilestones(); state.restoreNotice = ""; remember(null);
  retry = () => changeProject(state.projectId);
  const job = begin("milestones", "Loading milestones…", true);
  if (!projectId) { finish(job); return; }
  try { await loadMilestones(job); } catch (error) { fail(job, error); }
}
function changeMilestone(kind, id, checked) {
  const previous = state.milestoneSelection;
  if (kind === "all") {
    state.milestoneSelection = checked ? allMilestones() : emptyMilestones();
  } else {
    const next = previous.mode === "all" ? emptyMilestones() : copy(previous);
    if (kind === "none") next.includeNoMilestone = checked;
    else next.ids = [...new Set(checked ? [...next.ids, id] : next.ids.filter(value => value !== id))].sort();
    state.milestoneSelection = next;
  }
  state.restoreNotice = ""; remember(selectedScope());
  // Draft changes never issue a request or change the displayed map.
  if (state.pending === "map") { active?.controller.abort(); active = null; generation++; }
  state.pending = ""; state.phase = "ready"; state.message = ""; state.error = "";
  emit();
}
async function loadMap(refresh = true) {
  const selection = selectedScope();
  retry = () => loadMap(true);
  const job = begin("map", refresh ? "Refreshing issues…" : "Loading issues…",
    selectionKey(selection) !== selectionKey(state.snapshot?.selection));
  if (!selection) { finish(job); return; }
  try {
    if (refresh) mapCache.clear();
    const missing = refresh ? selection : mapCache.missing(selection);
    let snapshot;
    if (missing) {
      const loaded = await json("map", {signal: job.controller.signal, method: "POST", body: {selection: missing, refresh}});
      if (!current(job)) return;
      if (selectionKey(loaded.selection) !== selectionKey(missing)) throw new Error("The server returned a different scope. Retry your selection.");
      // Preserve an exact server answer. For incremental loads, project the
      // union with previously enumerated milestones and re-run graph analysis.
      snapshot = selectionKey(missing) === selectionKey(selection) ? loaded : mapCache.project(selection, preferences?.review, loaded);
      if (loaded.meta.stale || !Object.values(loaded.meta.completeness).every(Boolean)) mapCache.clear();
      else mapCache.add(loaded);
    } else snapshot = mapCache.project(selection, preferences?.review);
    state.snapshotReceivedAt = performance.now();
    state.snapshot = snapshot; state.stale = snapshot.meta.stale; state.source = snapshot.meta.source;
    if (!snapshot.nodes.some(n => n.id === state.pinnedIssueId)) state.pinnedIssueId = null;
    const focusScope = $("scope-fields").contains(document.activeElement);
    state.scopeCollapsed = true;
    finish(job, refresh ? "Refresh finished." : "");
    if (focusScope) $("scope-toggle").focus({preventScroll: true});
  } catch (error) { if (current(job)) mapCache.clear(); fail(job, error); }
}

function selectIssue(id, {focusDetails = true} = {}) {
  if (!state.visibleSnapshot?.nodes.some(n => n.id === id)) return false;
  if (!$("details").contains(document.activeElement)) returnFocus = document.activeElement;
  $("issue-details").open = true;
  state.pinnedIssueId = id; emit();
  if (focusDetails) $("detail-title").focus({preventScroll: true});
  return true;
}
function clearPinnedIssue({restoreFocus = true} = {}) {
  if (!state.pinnedIssueId) return;
  const id = state.pinnedIssueId; state.pinnedIssueId = null; emit();
  const card = document.getElementById(`issue-${id}`);
  if (restoreFocus) (returnFocus?.isConnected ? returnFocus : card || $("search")).focus({preventScroll: true});
}
function setSearch(query) { state.query = String(query); emit(); }

// C2 consumes copies of this state and owns #map through its renderer. No host
// callbacks, credentials or framework are involved.
window.ldm = Object.freeze({
  getState: () => copy(state),
  subscribe(listener) { listeners.add(listener); listener(copy(state)); return () => listeners.delete(listener); },
  selectIssue, clearPinnedIssue, setSearch, refresh: () => loadMap(true), cancel,
});

const optionKeys = new Map();
function renderSelect(id, items, value, disabled, placeholder) {
  const key = JSON.stringify(items);
  if (optionKeys.get(id) !== key) {
    const options = [new Option(placeholder, ""), ...items.map(item => new Option(item.name, item.id))];
    $(id).replaceChildren(...options); optionKeys.set(id, key);
  }
  $(id).value = value; $(id).disabled = disabled;
}
let milestoneKey = "";
function renderProjects() {
  const query = state.projectQuery.trim().toLocaleLowerCase();
  const projects = state.projects.filter(p => !query || p.name.toLocaleLowerCase().includes(query));
  const key = JSON.stringify(projects);
  if (optionKeys.get("project") !== key) {
    const groups = new Map();
    const order = {started: 0, planned: 1, backlog: 2, paused: 3, completed: 4, canceled: 5};
    const sortedProjects = [...projects].sort((a, b) =>
      (order[a.status?.type] ?? 6) - (order[b.status?.type] ?? 6) ||
      (a.status?.position ?? 0) - (b.status?.position ?? 0) || a.name.localeCompare(b.name));
    for (const project of sortedProjects) {
      const name = project.status?.name || "No status";
      if (!groups.has(name)) { const group = document.createElement("optgroup"); group.label = name; groups.set(name, group); }
      groups.get(name).append(new Option(project.name, project.id));
    }
    $("project").replaceChildren(new Option("Choose a project", ""), ...groups.values());
    optionKeys.set("project", key);
  }
  $("project").value = state.projectId;
  $("project").disabled = !state.projectsReady;
  $("project-search").disabled = !state.projectsReady;
  $("project-search").value = state.projectQuery;
  $("project-empty").hidden = !state.projectsReady || Boolean(projects.length);
}
function renderMilestones() {
  const key = JSON.stringify(state.milestones);
  if (key !== milestoneKey) {
    milestoneKey = key;
    const choices = [{kind: "all", name: "All (*)"}, ...state.milestones.map(m => ({kind: "id", ...m})), {kind: "none", name: "No milestone"}];
    $("milestone-options").replaceChildren(...choices.map(choice => {
      const label = document.createElement("label"), input = document.createElement("input");
      input.type = "checkbox"; input.dataset.kind = choice.kind; input.dataset.id = choice.id || "";
      const name = textElement("span", choice.name);
      if (choice.kind !== "all") { label.style.setProperty("--milestone", milestoneColour(choice.id || null)); label.classList.add("milestone-choice"); }
      label.append(input, name); return label;
    }));
  }
  $("milestones").disabled = !state.milestonesReady;
  for (const input of $("milestone-options").querySelectorAll("input")) {
    const m = state.milestoneSelection;
    input.checked = input.dataset.kind === "all" ? m.mode === "all" : m.mode === "explicit" &&
      (input.dataset.kind === "none" ? m.includeNoMilestone : m.ids.includes(input.dataset.id));
  }
}
function scopePrompt() {
  if (!state.teamsReady) return "Choose a scope to explore issues.";
  if (!state.teams.length) return "No accessible teams were found.";
  if (!state.teamId) return "Choose a team to begin.";
  if (state.projectsReady && !state.projects.length) return "No accessible projects were found for this team.";
  if (!state.projectId) return "Choose a project for this team.";
  if (!state.selection) return "Choose one or more milestones, All (*), or No milestone to load issues.";
  if (selectionKey(state.selection) !== selectionKey(state.snapshot?.selection)) return "Selection changed. Load issues to apply.";
  if (state.snapshot?.nodes.length === 0) return "No issues match this scope.";
  if (state.snapshot && !state.visibleSnapshot?.nodes.length) return "No issues match the visibility filters. Enable the show options to include hidden issues.";
  return "";
}
function readableTime(value) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "Unknown time" : date.toLocaleString(undefined, {dateStyle: "medium", timeStyle: "medium"});
}
function render() {
  renderSelect("team", state.teams, state.teamId, !state.teamsReady, "Choose a team");
  renderProjects();
  $("scope-fields").hidden = state.scopeCollapsed;
  $("scope-toggle").textContent = state.scopeCollapsed ? "Change filters" : "Hide filters";
  $("scope-toggle").setAttribute("aria-expanded", String(!state.scopeCollapsed));
  const shown = state.snapshot?.selection || state.selection;
  const projectName = state.projects.find(p => p.id === (shown?.projectId || state.projectId))?.name;
  const scopeName = shown?.milestones.mode === "all" ? "All milestones" : shown ? `${shown.milestones.ids.length + Number(shown.milestones.includeNoMilestone)} milestone groups` : "Choose milestones";
  $("scope-summary").textContent = [state.teams.find(t => t.id === state.teamId)?.name, projectName, scopeName].filter(Boolean).join(" / ");
  $("load").disabled = !state.selection || state.phase === "loading";
  $("refresh").title = "Fetch current issues and dependencies from Linear";
  renderMilestones();
  $("identity").textContent = state.identity ? `${state.identity.workspace.name} · ${state.identity.user.name}` : "Workspace identity unavailable";
  $("source").hidden = state.source !== "fixture";
  $("preference-notice").textContent = state.preferenceNotice;
  $("restore-notice").textContent = state.restoreNotice;
  $("refresh").disabled = !state.snapshot || !state.selection || state.phase === "loading";
  $("cancel").hidden = state.phase !== "loading";
  $("retry").hidden = !retry || !["error", "cancelled"].includes(state.phase);
  $("search").disabled = !state.snapshot; $("search").value = state.query;
  $("show-context").checked = state.visibility.showContext;
  $("show-canceled").checked = state.visibility.showCanceled;
  $("map").setAttribute("aria-busy", String(state.phase === "loading"));
  renderStatus();
  const meta = state.snapshot?.meta;
  if (meta) $("refresh").title += `\nLast complete success: ${meta.lastSuccessfulAt ? readableTime(meta.lastSuccessfulAt) : "none yet"} · Data fetched: ${readableTime(meta.fetchedAt)}`;
  const warnings = [...Object.values(state.selectorWarnings).flat(), ...(meta ? metaWarnings(meta) : [])];
  if (state.stale && !meta?.stale) warnings.push("Stale data — refresh did not finish; showing the previous snapshot for this scope.");
  $("warnings").replaceChildren(...[...new Set(warnings)].map(message => textElement("p", message)));
  const counts = state.visibleSnapshot?.counts;
  const hiddenCount = (state.snapshot?.nodes.length || 0) - (state.visibleSnapshot?.nodes.length || 0);
  $("summary").textContent = counts ? `${counts.primary} selected · ${counts.context} context · ${counts.unavailable} unavailable shown${hiddenCount ? ` · ${hiddenCount} hidden` : ""}` : "";
  $("search-summary").textContent = state.query && state.snapshot ? `${state.matchingIds.length} search matches in visible issues` : "";
  const milestoneIds = new Set((state.visibleSnapshot?.nodes || []).filter(n => n.issue).map(n => n.issue.milestoneId));
  const milestones = state.milestones.filter(m => milestoneIds.has(m.id));
  const knownIds = new Set(milestones.map(m => m.id));
  for (const id of milestoneIds) if (!knownIds.has(id)) milestones.push({id, name: id === null ? "No milestone" : `Name unavailable (${id})`});
  $("milestone-legend").replaceChildren(...milestones.map(m => {
    const item = textElement("span", m.name); item.style.setProperty("--fill", milestoneColour(m.id)); return item;
  }));
  $("focus-view").checked = state.view.focusView;
  renderMap($("map"), {...state, snapshot: state.visibleSnapshot}, selectIssue, clearPinnedIssue, scopePrompt());
  renderDetails();
}
function safeLinearURL(value) {
  try {
    const url = new URL(value);
    return url.protocol === "https:" && url.hostname === "linear.app" && !url.port && !url.username && !url.password ? url.href : null;
  } catch { return null; }
}
for (const item of document.querySelectorAll("#status-key .legend > span")) {
  const status = item.className;
  if (status.endsWith("-key")) continue;
  item.classList.add("state-key"); item.prepend(stateIcon(status));
}
const readinessLabels = {clear: "Dependency-clear", blocked: "Blocked", attention: "Needs attention", unknown: "Unknown", not_applicable: "Not assessed"};
const reasonLabels = {incomplete_data: "Dependency evidence is incomplete", unknown_state: "Unknown workflow state", canceled_blocker: "Cancelled prerequisite needs attention", unknown_blocker: "Prerequisite has an unknown state", unavailable_blocker: "Prerequisite is unavailable"};
let detailSnapshot, detailId, detailStale;
function renderDetails() {
  const node = state.snapshot?.nodes.find(n => n.id === state.pinnedIssueId);
  if (node && detailId !== node.id) $("details").scrollTop = 0;
  if (!node) {
    detailId = null;
    const heading = textElement("h2", "Issue details"); heading.id = "detail-title"; heading.tabIndex = -1;
    $("detail-content").replaceChildren(heading, textElement("p", "Select an issue on the map to see its details and dependencies.", "hint"));
    return;
  }
  if (detailSnapshot === state.visibleSnapshot && detailId === node.id && detailStale === state.stale) return;
  detailSnapshot = state.visibleSnapshot; detailId = node.id; detailStale = state.stale;
  const focused = $("detail-content").contains(document.activeElement);
  const issue = node.issue, content = $("detail-content");
  const heading = textElement("h2", issue?.title || "Unavailable issue");
  heading.id = "detail-title"; heading.tabIndex = -1;
  content.replaceChildren(textElement("p", issue?.identifier || "Known dependency endpoint", "eyebrow"), heading);
  if (node.scope !== "primary") {
    content.append(textElement("p", node.scope === "unavailable" ?
      `Unavailable endpoint (${node.unavailableReason || "unknown reason"}). Its title, status and other details cannot be confirmed.` :
      `External context · ${node.contextReasons.join(", ") || "outside the selected scope"}. This issue's own dependencies have not been fully loaded.`, "notice"));
  }
  if (state.stale || !Object.values(state.snapshot.meta.completeness).every(Boolean)) content.append(textElement("p", "This snapshot is stale or partial. Dependencies and status may be missing or out of date.", "notice"));
  if (issue) {
    const fields = document.createElement("dl");
    const milestone = milestoneName(issue.milestoneId, state.milestones);
    for (const [label, value] of [["Status", `${issue.state.name} (${issue.state.type})`], ["Assignee", issue.assignee?.name || "Unassigned"], ["Milestone", milestone], ["Readiness", node.scope === "primary" && ["completed", "canceled"].includes(issue.state.type) ? "Not applicable" : readinessLabels[node.readiness.status] || node.readiness.status]]) {
      fields.append(textElement("dt", label), textElement("dd", value));
    }
    content.append(fields);
    for (const reason of node.readiness.reasons) content.append(textElement("p", reasonLabels[reason] || reason, "notice"));
    const href = safeLinearURL(issue.url);
    if (href) {
      const link = textElement("a", "Open in Linear ↗", "linear-link");
      link.href = href; link.target = "_blank"; link.rel = "noopener noreferrer"; content.append(link);
    } else content.append(textElement("p", "A safe Linear link is unavailable.", "hint"));
  }
  const uncertain = node.scope !== "primary" || state.stale || !Object.values(state.snapshot.meta.completeness).every(Boolean);
  for (const [title, direction] of [["Direct prerequisites", "incoming"], ["Direct dependents", "outgoing"]]) {
    content.append(textElement("h3", title));
    const ids = [...new Set(state.snapshot.edges.filter(e => direction === "incoming" ? e.target === node.id : e.source === node.id).map(e => direction === "incoming" ? e.source : e.target))];
    if (!ids.length) content.append(textElement("p", uncertain ? "None recorded in the available data; this does not confirm there are none." : "None recorded within API visibility.", "hint"));
    const list = document.createElement("ul"); list.className = "relations";
    for (const id of ids) {
      const neighbor = state.snapshot.nodes.find(n => n.id === id);
      const li = document.createElement("li"), button = document.createElement("button");
      button.type = "button";
      button.append(textElement("strong", neighbor?.issue?.identifier || "Unavailable issue"),
        textElement("span", neighbor?.issue?.title || "Known endpoint cannot be read"),
        textElement("small", `${neighbor?.issue?.state.name || "Status unknown"} · ${neighbor?.scope || "unavailable"}`),
        textElement("small", direction === "incoming" ? (neighbor?.issue?.state.type === "completed" ? "Prerequisite · Done / satisfied" : "Prerequisite of selection") : "Depends on selection"));
      button.disabled = !neighbor || !isVisible(neighbor);
      if (neighbor && !isVisible(neighbor)) button.append(textElement("small", "Hidden by visibility filters"));
      button.addEventListener("click", () => selectIssue(id)); li.append(button); list.append(li);
    }
    content.append(list);
  }
  content.append(textElement("p", "Arrows mean prerequisite → dependent. A dependent may have other blockers; this relationship does not guarantee readiness.", "hint"));
  if (focused) heading.focus({preventScroll: true});
}

$("team").addEventListener("change", e => void changeTeam(e.target.value));
$("project").addEventListener("change", e => void changeProject(e.target.value));
$("project-search").addEventListener("input", e => { state.projectQuery = e.target.value; renderProjects(); });
$("scope-toggle").addEventListener("click", () => { state.scopeCollapsed = !state.scopeCollapsed; emit(); });
$("load").addEventListener("click", () => void loadMap(false));
$("milestone-options").addEventListener("change", e => changeMilestone(e.target.dataset.kind, e.target.dataset.id, e.target.checked));
$("search").addEventListener("input", e => setSearch(e.target.value));
$("show-context").addEventListener("change", e => changeVisibility("showContext", e.target.checked));
$("show-canceled").addEventListener("change", e => changeVisibility("showCanceled", e.target.checked));
$("focus-view").addEventListener("change", e => {
  state.view.focusView = e.target.checked;
  try { localStorage.setItem(viewKey, JSON.stringify(state.view)); } catch { /* The current view still works without storage. */ }
  emit();
});
$("issue-details").addEventListener("toggle", () => {
  if (!$("issue-details").open) clearPinnedIssue({restoreFocus: false});
});
$("refresh").addEventListener("click", () => void loadMap(true));
$("cancel").addEventListener("click", cancel);
$("retry").addEventListener("click", () => void retry?.());
document.addEventListener("keydown", e => { if (e.key === "Escape" && state.pinnedIssueId) { e.preventDefault(); clearPinnedIssue(); } });
restoreSidebar();
void initialize();
// Optional hints only: live assembly has no demo route. Its failure cannot block scope loading.
void json("demo", {optional: true}).then(demo => { state.demo = demo; emit(); }).catch(() => {});
