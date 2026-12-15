---
kind: plan
title: Ledger export
read_when: you are exporting invoices to the ledger
status: waiting
roadmap: roadmap:ledger-export
changes: ["code:server/billing/void.go"]
---
## Goal
Export every issued invoice and credit note to the ledger nightly.
## Steps
- [ ] Write the nightly job
  check: the job log shows a count
