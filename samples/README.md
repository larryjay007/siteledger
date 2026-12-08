# Synthetic sample documents

Every company, person, vehicle number and amount in these files is **made up**. Each page
says so in red at the bottom. They exist to test SiteLedger and to demonstrate it without
using anyone's real paperwork.

There are five scenarios, matching the acceptance scenarios in [`docs/MVP.md`](../docs/MVP.md).
Each folder in [`pdfs/`](pdfs/) holds one purchase's four documents: a purchase order, a
delivery note, a site receiving report and an invoice.

| Folder | What it tests | What SiteLedger should conclude |
|---|---|---|
| `A-normal` | 100 ordered, dispatched, received, invoiced. The supplier's name is written four ways. | No discrepancy. |
| `B-quantity-discrepancy` | 100 ordered, dispatched and invoiced, but the site counted 92. | Flag 8 lengths between received and invoiced. Not an accusation. |
| `C-partial-delivery` | 100 ordered, 60 delivered, 40 scheduled for 18 Dec 2026. | No shortage: 40 outstanding. |
| `D-missing-po-reference` | The invoice names neither the order nor the delivery note. | Suggest the match from other evidence and ask a person to confirm. |
| `E-duplicate-invoice` | The invoice arrives again as an identical copy and as a re-saved copy. | Flag possible duplicates, count the invoice once. |

The same material is written differently by each party on purpose ("12mm reinforcement
bar (Y12), 12m lengths", "12mm rebar, 12m", "Y12 bars, 12m"), because real paperwork does
that and matching has to cope with it.

[`manifest.json`](manifest.json) lists every document with its reference, date, supplier,
line items and the references it prints, plus the expected result of each scenario. Later
stages test against it.

## Regenerate

```
cd samples
npm install
npm run generate
```

The generator ([`generate.mjs`](generate.mjs)) and the scenarios as data
([`scenarios.mjs`](scenarios.mjs)) are the source of truth. The PDFs are committed so they
can be used without running anything. Money is held in whole kobo, so no amount is rounded.

## Reading the text out of these PDFs

The PDFs hold real text, not images. One thing learned while checking them: with some
`pdftotext` versions, `-layout` mode can put a right-aligned number on the wrong line of a
table. The `-table` mode reads these documents correctly. The extraction stage should not
assume one mode is right everywhere and should be tested against these files.
