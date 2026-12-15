---
kind: spec
sign: billing
title: Invoicing
read_when: changing how invoices are created, numbered or voided
---

Preamble sentence.

## Numbering
read_when: you assign, change or explain an invoice number
covers: src/billing/number.go, src/billing/number_test.go

Numbers are issued per workspace.

```
## not a heading
```

### Detail
More text.

## Voiding
read_when: an issued invoice has to be cancelled
covers:
id: cancel

Voiding keeps the number.
