# Plan

Hackathon window: 7 to 20 December 2026. Solo. The plan works backwards from the demo: a
working end-to-end workflow beats a wide, half-working product.

## Stages

Each stage ends with something that runs, a test that proves it, and a commit.

| # | Target date | Stage | Done when |
|---|---|---|---|
| 1 | 8 Dec | **Skeleton**: Go server with a health endpoint and a test; React + TypeScript + Vite app that calls it | both run locally and the page shows the server's answer |
| 2 | 9 Dec | **Projects**: database role and schema, migration runner, create / list / open projects | a project survives a restart |
| 3 | 10 Dec | **Upload**: type and size checks, safe storage, SHA-256, duplicate flag, upload screen | a PDF uploads, a copy is flagged, a `.exe` is refused |
| 3b | 10 Dec | **Early deploy** of the skeleton to find hosting problems while they are cheap | a public URL shows the health page |
| 4 | 11 Dec | **Page text** from PDFs; **the synthetic document set** for scenarios A to E | every sample yields text per page |
| 5 | 12 to 13 Dec | **Model**: classification, extraction with a strict schema, validation, provenance; review screen with the document beside the fields | an extracted value links to its page and text; a correction keeps the original |
| 6 | 14 Dec | **Matching** with strengths and reasons, and its tests | scenarios C, D, E behave as specified |
| 7 | 15 Dec | **Reconciliation** with exact arithmetic, and its tests | scenarios A and B pass as automated tests |
| 8 | 16 Dec | **Discrepancies**: evidence, status, notes, history; dashboard | "show me the evidence" works end to end |
| 9 | 17 Dec | **Design pass**: hierarchy, empty, loading and error states, responsive layout | someone unfamiliar can use it without help |
| 10 | 18 Dec | **Full run** of all scenarios on the deployed app; fix what breaks | the demo path works three times in a row |
| 11 | 19 Dec | **Demo video** (two minutes at most), pitch, post on X with `#zurahack` and `@zura_hack` | the post is public |
| 12 | 20 Dec | **Buffer and submission** | submitted before the deadline, ideally the evening before |

## The cut line

If the schedule slips, cut in this order and keep the workflow whole:

1. Image and scanned-document support (OCR). Text PDFs only.
2. One invoice covering several orders. Built narrowly, as an order number on each row (see `docs/DATABASE.md`); only the polish around it is cuttable, never the rule that an invoice nobody has split is held out rather than guessed onto one order.
3. Dashboard "recent activity" detail; keep the counts.
4. Material alignment suggestions by the model; fall back to the person pairing rows.

**Never cut:** the evidence link on every discrepancy, the person's confirmation step, the
rule that the model does not calculate, and the automated tests for scenarios A to E.

## Risks

| Risk | What we do |
|---|---|
| The model misreads messy documents | the human review step is part of the product; synthetic documents include deliberate variation; every output is validated |
| Hosting surprises on the last day | deploy a skeleton early (stage 3b) |
| Database setup friction | settle it in stage 2, with a one-time command |
| Scope creep | `MVP.md` is the boundary; a new idea goes on a list, not into the code |
| A claim the demo cannot back | the pitch uses only numbers we measured on synthetic data, labelled as such |

## The demo, in two minutes

1. The problem in one sentence, with a real-looking mismatch on screen (10 s).
2. Upload four documents for one purchase (15 s).
3. The app says what each is and shows the extracted fields beside the page; fix one value (25 s).
4. The app groups them and shows why (15 s).
5. Reconciliation: ordered 100, dispatched 100, **received 92**, invoiced 100. A flagged
   difference of 8, with the page and text it came from (30 s).
6. Record a note and a status; show the history (15 s).
7. One line on what comes next (10 s).

## Working agreements

- Small commits, each with one purpose and a message that says what and why.
- No secrets in Git, ever. `.env` is ignored; `.env.example` lists names only.
- All demo data is synthetic and labelled so.
- Tests before trust: matching and reconciliation are written test-first against the scenarios.
