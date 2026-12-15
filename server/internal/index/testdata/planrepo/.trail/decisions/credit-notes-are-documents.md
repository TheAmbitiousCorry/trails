---
kind: decision
sign: billing
title: Credit notes are separate documents
read_when: someone proposes editing an issued invoice
decided_by: corry
decided_at: 2026-12-10
words: |
  Never edit an issued invoice. Make a credit note.
changes: [plan:credit-notes, "spec:docs/context/billing.md#voiding", "code:server/billing/"]
supersedes: [decision:void-by-edit]
---
Why: totals drift when an issued invoice changes. Rejected: a reason field on the invoice.
