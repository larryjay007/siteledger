# MVP requirements

## The problem

On a construction purchase, the paperwork about one delivery lives in four different
records, written by different people at different times:

| Record | Written by | Says |
|---|---|---|
| Purchase order | the contractor | what was ordered, at what price |
| Dispatch note | the supplier | what the supplier says it sent |
| Receiving report | the site | what the site says arrived |
| Invoice | the supplier | what the supplier is charging |

They are rarely compared line by line. When they disagree, the contractor often finds out
when the invoice is already due. This product reads the four records, groups the ones that
belong together, compares them with ordinary arithmetic, and shows every difference next to
the evidence it came from.

**Product promise:** what was ordered, what was dispatched, what arrived and what was charged.

## Users

Small and medium general building contractors in Nigeria: project managers, quantity
surveyors, site engineers, procurement officers and owners. Not technical people. The
interface says "needs review", never "validation error".

## The one workflow the MVP must do perfectly

1. Create a project.
2. Upload a purchase order, a dispatch note, a receiving report and an invoice (PDF).
3. The system says what each document is, and the user can correct it.
4. The system extracts the fields and line items. The user checks them and corrects them.
5. The system groups documents that belong to the same purchase, and says how sure it is.
6. The system compares quantities and prices with ordinary code, and lists the differences.
7. Each difference shows its evidence, and the user records a status and a note.

The demo is this workflow, end to end, on synthetic documents.

## Rules that do not bend

- **Never invent a value.** A field the document does not contain is empty, and shown as empty.
- **The model never does the arithmetic and never decides alone.** It reads. Code calculates
  and matches. A person confirms.
- **Never call a difference fraud, theft or misconduct.** A discrepancy is "needs review".
- **A partial delivery is not a shortage.** Only report a shortage when the schedule says
  nothing more is coming, and say "unable to determine" when it does not.
- **Every extracted value links back to its page and the text it came from.** Corrections
  keep the original value next to the new one.
- **All demo data is synthetic and says so.**

## In scope

Projects. Upload (PDF; images only if time allows). Classification. Structured extraction
with multiple line items. Human verification with provenance. Document matching with
strength levels. Quantity and price reconciliation. Missing-document detection. Duplicate
detection. Discrepancy statuses, notes and history. A dashboard.

## Out of scope

Marketplace, payments, accounting, inventory, GPS, WhatsApp, BIM, mobile apps, supplier
ordering, multi-agent AI. Also, deliberately for now: **user accounts and login.** The MVP
is a single-workspace demo. This is a trade-off, not an oversight: a login screen costs a
day and proves nothing to a judge. Uploads are still validated and stored safely.

## Acceptance scenarios

| | Scenario | Expected |
|---|---|---|
| A | 100 ordered, 100 dispatched, 100 received, 100 invoiced | no quantity discrepancy |
| B | 100, 100, 92 received, 100 invoiced | flag 8 units between received and invoiced |
| C | 100 ordered, 60 delivered, 40 scheduled later | no shortage reported; 40 shown as outstanding |
| D | invoice has no PO reference | suggest a match from other evidence; ask for review unless confident |
| E | the same invoice uploaded twice | flagged as a possible duplicate, not counted twice |

Plus: supplier name variants (ABC Steel, ABC Steel Ltd, ABC Steel Limited), material
wording variants (12mm rebar, Y12 bars), different units, a wrongly extracted quantity,
conflicting project names, and missing fields.

## Definition of done

The seven-step workflow runs on documents the app has never seen, the five scenarios pass as
automated tests, and a stranger can follow the README to run it.
