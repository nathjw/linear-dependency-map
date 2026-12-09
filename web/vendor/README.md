# Embedded Dagre

`dagre-1.1.8.min.js` is the unmodified browser distribution from
`@dagrejs/dagre` **1.1.8**, including `@dagrejs/graphlib` **2.2.4**.
Both are MIT licensed; original notices are in `dagre-LICENSE` and
`graphlib-LICENSE`. No CDN, package manager or Node process is used at runtime.
Go embeds these files; `layout-worker.js` loads the bundle from this origin.

- Upstream: https://github.com/dagrejs/dagre
- Source commit: `7e4d15f191678f7f05f3c86d9071a193230e7e00`
- Package: https://registry.npmjs.org/@dagrejs/dagre/-/dagre-1.1.8.tgz
- Package integrity (verified before extraction):
  `sha512-5SEDlndt4W/LaVzPYJW+bSmSEZc9EzTf8rJ20WCKvjS5EAZAN0b+x0Yww7VMT4R3Wootkg+X9bUfUxazYw6Blw==`
- Bundle SHA-256:
  `c35b8d6f410ce7bdd302fc00cad27331184e52b2e738609e55ae3bbb4fb4849f`
- Bundle size: 97,200 bytes; extracted from `package/dist/dagre.min.js`.
- Graphlib license source: https://registry.npmjs.org/@dagrejs/graphlib/-/graphlib-2.2.4.tgz
- Retrieved: 9 December 2026.

Layout configuration uses top-to-bottom ranks, network-simplex for small maps
(at most 120 nodes and 500 edges), and the faster longest-path ranker for larger
maps. This is a placement choice, unrelated to the product's server-computed
longest dependency chain; no nodes or edges are dropped. Dagre's internal cycle breaking is
never used to rewrite stored dependency directions. The renderer consumes the
restored routes by original source/target IDs, including self loops.
