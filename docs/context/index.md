# Trails spec index

Core

1. [Principles](./core/principles.md)
   > What Trails is for, what it refuses to do, and the rules every other spec obeys.
2. [Entries](./core/entries.md)
   > The unit of knowledge: five kinds, size caps, anchors, trust tiers, versions.
3. [Signs](./core/signs.md)
   > The tree agents walk: signs, edges, fan-out cap, prerequisites, orient and local view.
4. [Trail](./core/trail.md)
   > Sessions, events, gaps, and the heat and route views computed from them.
5. [MCP](./core/mcp.md)
   > The only agent interface: ten tools, their inputs, responses, and refusals.
6. [Web UI](./core/web_ui.md)
   > The human interface: map, sign and entry pages, session trails, queues, tags, rejections.
7. [Storage](./core/storage.md)
   > SQLite schema outline, FTS5 search, process layout, embedding.
8. [Adapters](./core/adapters.md)
   > Agent neutrality: what the server offers every runtime, the two hook endpoints, what an adapter contains.
9. [Documents](./core/documents.md)
   > Entries as files under `.trail/` and plain Markdown read in place from the folders in `.trail/settings.yml`: formats, problems, and the `check`, `outline`, `read`, `search` and `look` commands.
10. [Resources](./core/resources.md)
   > The resource bus: slots, rules, the queue and its leases, the `trails bus` commands and HTTP routes.
