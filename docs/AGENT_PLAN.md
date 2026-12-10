# The Investigator agent (AI & agents track)

Status: **approved 2026-12-09; built, tested against the live model and deployed 2026-12-10, with a stored investigation on the shared demo. Still to do: the demo video.**

## 1. What it is

When a finding needs review, a person presses **Investigate**. One bounded, read-only, model-driven agent
then works through the project's records:

- it decides which tool to use next, from what the last tool returned;
- it follows the evidence (remarks, other documents, searches);
- it reports what the records establish, what stays unexplained, what evidence is still needed and what
  to verify next.

A person reads it and decides. It is one agent with read-only tools and a budget. It is not multi-agent
and not autonomous, and it is never described that way.

> AI investigates. Deterministic software calculates and reconciles. A person verifies and decides.

## 2. The loop (Go, `internal/agent`)

- The agent gets a goal bound to one finding in one project.
- Each turn the model answers with structured JSON through the existing `llm.Generator`:
  - **use tools:** up to 3 named tools, each with arguments and a reason; or
  - **finish:** a structured report.
- Go validates the answer, runs the tools and returns the results as labelled facts. Then the next turn.
- Budget: at most **6 model calls** and **60 seconds**. A malformed answer, an unknown tool or bad
  arguments are reported back to the model and counted; they never crash the run. When the budget runs out
  the steps so far are kept and the investigation is marked **stopped early**, never presented as conclusive.
- The sequence is whatever the model chooses. Nothing is scripted.

## 3. Tools (all read-only, all scoped to the one project in Go)

| Tool | Returns |
|---|---|
| `get_finding` | The bound finding: the program's exact figures, the money at stake, its evidence, its status |
| `get_purchase` | The purchase: its documents, the four totals per material, what is still due, documents held out, open questions |
| `get_document` | One document's confirmed fields and rows, with the page and quote for each, and whether a person corrected it |
| `read_page` | The text of one page of one document |
| `search_documents` | Where a word or reference appears in the project's pages, or that it does not |
| `get_history` | People's notes and decisions on the finding, and earlier investigations (labelled as AI output) |

The finding and the purchase are fixed by the investigation, so the model cannot ask for another. A
document id the model supplies is checked against the project in Go. There is no calculator, payment,
write, status or messaging tool.

## 4. Facts: the model never writes a number

Every tool result is a list of **labelled facts**, each with an id such as `F7`:

- its text;
- its exact value (when it has one);
- where it came from: a document, a page and a quote, or the program's own reconciliation, or a person.

The model's report is a list of **claims**. A claim has:

- a classification: `established_fact`, `unresolved_question`, `evidence_gap` or `suggested_action`;
- text that refers to facts by id, for example "The receiving report records {F7} lengths";
- the ids of the facts that support it.

Go then checks, and the model is not trusted to check itself:

1. **Numbers.** A bare number in the text is rejected: it must be written as `{F#}`, and Go fills in the
   fact's exact value. An identifier such as `DN-88290` or `12mm` is allowed only if it appears in
   something a tool returned.
2. **Quotations.** A quoted phrase must appear, ignoring spacing and capitals, in the stored text of a page
   of a document that the claim's own facts point to. A quote that is only in some other document is
   rejected.
3. **Support.** An `established_fact` needs at least one supporting fact that came from a document, the
   program's reconciliation or a person. An earlier AI report is never evidence. Causal wording ("because",
   "caused by") is rejected in an established fact.
4. **No accusations.** Fraud, theft and similar wording is rejected in every part of the report.
5. **Money.** The financial exposure is shown only by naming the program's own amount fact.

A claim that fails is removed, and the report says how many were removed and why. If the budget allows,
the model gets one turn to correct them. The page says "checked against the documents", never "verified
true": Go can check that a quote exists and that a number came from a tool, but not that the model
interpreted a true quote correctly. A person still decides.

## 5. Storage and freshness

Migration 0010 adds `investigations`:

- the project and the finding's fingerprint;
- a **signature of the confirmed data** the agent saw (the finding, its purchase's totals, and the
  confirmed fields and rows of the purchase's documents);
- the status, the steps (tool, arguments, reason, what came back), the facts and the report;
- the model, the prompt version and the number of model calls used.

When that signature no longer matches the data, the investigation is shown as **Out of date**. People's
notes stay separate from AI reports and are labelled differently. Row-level security is on.

## 6. API

- `POST /api/projects/{id}/discrepancies/{discId}/investigations` starts one (202). It runs in the
  background. It is refused on the read-only demo, counts as an expensive request under the existing
  limit, and respects a global daily cap on agent model calls counted in the database.
- `GET /api/projects/{id}/discrepancies/{discId}/investigations` lists them, newest first, each marked
  current or out of date.
- `GET /api/projects/{id}/investigations/{invId}` returns one. The page asks again every second or so
  while it runs; each step is saved the moment it happens, so the progress shown is the real progress.
- A restart while one is running leaves it marked **interrupted**.

## 7. Shared demo and quota

The free model tier allows about 20 calls a day, and reading documents uses some. So:

- the demo's investigations are run once by me, stored and then shown to every visitor with no model call;
- on a visitor's own copy Investigate is rate limited and counts against the daily cap;
- one investigation runs at a time; when the cap is reached the page says so;
- I will not assume another model has its own quota without testing it.

## 8. The page

- **Investigate** on a finding. With a stored investigation it reads "View investigation".
- A **timeline** of the real steps, then the report: summary, established facts, unexplained, evidence
  gaps, suggested actions, financial exposure, and the evidence examined. Each claim links to its
  document and page.
- An **evidence map** of ordered → dispatched → received → invoiced, built from the program's totals (not
  from the agent), with the difference marked "unexplained".
- An **Out of date** badge.
- A drafted supplier message, marked "Draft — not sent", only if time allows.

## 9. Stages

0. Inspect the code (done: this document).
1. The loop, the tools and the fake-model tests. **Done.**
2. Report validation (numbers, quotations, language). **Done.**
3. Storage and freshness. **Done.**
4. API, background run, limits. **Done.**
5. The page. **Done** (checked in a browser against a stand-in API, so no model call was spent).
6. End-to-end on synthetic data: **done with a scripted model on the real database**
   (`internal/store/e2e_investigation_test.go`); live model runs as quota allows.
7. Demo preparation and the stored demo investigation. **Done 2026-12-10:** three live runs on a copy of
   scenario B tuned the checks (repeated units, thousands separators, evidence gaps must rest on an
   absence, malformed ids), then one investigation was stored on the shared demo's finding B (backup first,
   unlocked for the run, locked again; 3 model calls, nothing removed). `scripts/smoke-live.ps1` checks it.

If time runs short, cut in this order: the draft message, "add as a note", the live progress (show the
steps when it finishes). The loop, the tools and the validation are never cut.

## 10. Demo

Scenario B in the existing synthetic demo (PO/LKP2/0143, DN-88290, GRN-LKP2-032, INV-2026-3351). The
reconciliation engine reports "100 invoiced, 92 received: 8 lengths, 76,000.00". The agent should add what
the engine does not say: the delivery note also says 100, so the gap opened between dispatch and receipt;
the receiving report's only remark is "Counted at offloading by the store keeper", which does not say what
became of the 8; nothing in the project mentions damage, rejection or return. It must not claim to know
what happened to the 8 lengths.

## 11. Risks

- **Model quota.** The main schedule risk. Everything is built and tested against a fake model first.
- **Model quality in a loop.** A small free model may wander or stop early. The budget bounds it; the
  validation stops invented numbers and quotes; neither makes the reasoning good.
- **Honesty.** One bounded read-only agent. Nothing it says is called verified truth.
