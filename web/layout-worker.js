// The only layout dependency is embedded by Go and loaded from this origin.
importScripts("./vendor/dagre-1.1.8.min.js");

self.onmessage = ({data: {generation, nodes, edges}}) => {
  const started = performance.now();
  try {
    const graph = new dagre.graphlib.Graph({multigraph: true});
    // Optimise compact small maps; avoid network-simplex's expensive ranking on
    // dense selections. This changes placement only, never graph membership.
    const ranker = nodes.length <= 120 && edges.length <= 500 ? "network-simplex" : "longest-path";
    graph.setGraph({rankdir: "TB", ranker, nodesep: 28,
      edgesep: 8, ranksep: 48, marginx: 32, marginy: 32});
    for (const node of nodes) graph.setNode(node.id, {width: node.width, height: node.height});
    for (const edge of edges) graph.setEdge(edge.source, edge.target, {}, edge.id);
    self.postMessage({generation, stage: "Arranging cards and routing connectors"});
    dagre.layout(graph);
    // Dagre may temporarily reverse arcs to rank cycles. Read routes using the
    // original endpoints; dagre.layout restores their direction before returning.
    // Never derive domain edges, readiness or analysis from this mutable graph.
    self.postMessage({generation, result: {
      width: graph.graph().width, height: graph.graph().height,
      nodes: nodes.map(node => ({id: node.id, ...graph.node(node.id)})),
      edges: edges.map(edge => ({...edge, points: graph.edge({v: edge.source, w: edge.target, name: edge.id}).points})),
      layoutMs: performance.now() - started,
    }});
  } catch {
    self.postMessage({generation, error: "Layout could not be completed. No issues were omitted. Retry layout or choose a smaller scope."});
  }
};
