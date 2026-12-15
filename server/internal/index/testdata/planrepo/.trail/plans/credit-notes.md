---
kind: plan
title: Credit notes
read_when: you are issuing or reversing invoices
status: live
replaces: [plan:void-only]
roadmap: roadmap:credit-notes
changes: [spec:docs/context/billing.md#voiding, "code:server/billing/"]
---
## Goal
Issue a credit note against a voided invoice.
## Steps
- [x] Add the credit_notes table
  check: `go test ./billing -run TestCreditTable`
- [ ] Add the void route
  check: `curl -X POST :8080/void` returns 201
