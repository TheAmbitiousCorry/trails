# Billing

How invoices are issued and voided.

## Voiding

An issued invoice is voided by `server/billing/void.go`. A void keeps the number.

## Numbering

Numbers are issued per workspace, gap-free, at send time.
