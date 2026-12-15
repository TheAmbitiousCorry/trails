---
kind: procedure
sign: architecture
title: Refreshing a widget index
created: 2026-11-02
read_when: I added a widget field that should appear in quick search
tags: [backend]
aliases: [search misses a row I just wrote]
anchors:
  - file: src/widgets/index.go
  - range: src/widgets/search.go:40-88
  - dir: src/widgets/
  - commit: 0123abc
  - url: https://example.test/doc
    fetched: 2026-11-01
    hash: sha256:aa
links: {requires: [other-entry], see_also: []}
---
1. Add a column through a migration.
1. Call the refresh helper from every write path.
