---
kind: decision
sign: billing
title: A void edits the invoice in place
read_when: you wonder how a void was first stored
decided_by: corry
decided_at: 2026-11-02
words: |
  A void flips a flag on the invoice.
changes: ["code:server/billing/void.go"]
---
Kept until credit notes landed.
