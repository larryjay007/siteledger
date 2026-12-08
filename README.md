# SiteLedger

A construction records and procurement reconciliation platform.

SiteLedger helps small and medium general building contractors in Nigeria answer one
question about each purchase: **what was ordered, what was dispatched, what arrived, and
what was charged?** It reads the purchase order, dispatch note, receiving report and
invoice, groups the ones that belong together, compares them with ordinary arithmetic, and
shows every difference beside the evidence it came from.

Built solo for Zura Hack: Beta Edition (7 to 20 December 2026). All code in this repository
was written during the hackathon. All demo documents are synthetic and labelled as such.

**Status:** in development. The requirements, architecture, database design and plan are in
[`docs/`](docs/).

## Ground rules

- The AI model reads documents. It never does the arithmetic and never decides alone.
- A missing value stays missing. Nothing is invented.
- A difference is "needs review", never an accusation.
- Every value links back to the page and text it came from.
