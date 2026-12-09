// Shapes of the JSON the Go API returns. Keep these in step with the backend
// (backend/internal/store and backend/internal/httpapi).

export interface Health {
  status: string
  service: string
  /** Present only when the API has a database configured. */
  database?: string
}

export interface Project {
  id: string
  name: string
  description: string
  /** The shared demo: it can be read and copied, never changed. */
  readOnly: boolean
  createdAt: string
  updatedAt: string
}

export interface ProjectList {
  projects: Project[]
}

/** What the API accepts when creating a project. */
export interface NewProject {
  name: string
  description: string
}

export type DocumentStatus = 'uploaded' | 'processing' | 'ready_for_review' | 'verified' | 'failed'

export type DocumentType = 'purchase_order' | 'delivery_note' | 'receiving_report' | 'invoice' | 'unknown'

/**
 * One uploaded file. Fields later stages fill in are null until then: null means "not known
 * yet", never a guess.
 */
export interface DocumentRecord {
  id: string
  projectId: string
  originalFilename: string
  sha256: string
  sizeBytes: number
  mimeType: string
  pageCount: number | null
  docType: DocumentType | null
  status: DocumentStatus
  statusMessage: string
  /** The id of an earlier identical file in the same project, if there is one. */
  duplicateOf: string | null
  uploadedAt: string
  /** The document's own number as read from it and confirmed by a person; null until one is known. */
  reference: string | null
}

export interface DocumentList {
  documents: DocumentRecord[]
}

export type FieldName =
  | 'reference'
  | 'supplier_name'
  | 'document_date'
  | 'project'
  | 'po_reference'
  | 'delivery_note_reference'
  | 'scheduled_delivery_date'
  | 'remarks'
  | 'total_amount'

/** Where a value came from: the model, a model value a person corrected, or typed by hand. */
export type ValueSource = 'ai' | 'user_corrected' | 'manual'

export interface FieldValue {
  id: string
  name: FieldName
  value: string
  /** What the model first read. null when a person typed the value from nothing. */
  originalValue: string | null
  normalized: string
  source: ValueSource
  verified: boolean
  sourcePage: number | null
  sourceExcerpt: string
}

export interface LineItem {
  id: string
  lineNumber: number
  description: string
  specification: string
  unit: string
  /** The purchase order this row itself names; empty when it names none. */
  poReference: string
  /** Exact decimals as text ("92.0000"), or null when the document does not show them. */
  quantity: string | null
  unitPrice: string | null
  total: string | null
  currency: string
  rawQuantity: string
  rawUnitPrice: string
  rawTotal: string
  source: ValueSource
  verified: boolean
  sourcePage: number | null
  sourceExcerpt: string
}

export interface ExtractionRun {
  id: string
  provider: string
  model: string
  promptVersion: string
  status: 'ok' | 'failed'
  error: string
  warnings: string[]
  createdAt: string
}

export interface Extraction {
  run: ExtractionRun | null
  fields: FieldValue[]
  lineItems: LineItem[]
}

export interface PageText {
  pageNumber: number
  text: string
}

/** What a person can type for a material row. Numbers are text, checked by the server. */
export interface LineItemInput {
  description: string
  specification: string
  unit: string
  poReference: string
  quantity: string
  unitPrice: string
  total: string
}

/** A document as the matches screen shows it. */
export interface MatchDoc {
  /** Why the document is where it is, when that is not obvious. */
  note?: string
  documentId: string
  filename: string
  type: DocumentType | ''
  reference: string
  /** True once a person has confirmed the document's values. */
  verified: boolean
}

/** How a document sits in a purchase: tied by a printed number, or confirmed by a person. */
export interface MatchLink extends MatchDoc {
  strength: 'strong' | 'conflicting' | 'confirmed'
  basis: 'reference' | 'confirmed'
  reasons: string[]
}

export interface Purchase {
  key: string
  label: string
  documents: MatchLink[]
}

export interface MatchCandidate {
  transactionKey: string
  transactionLabel: string
  strength: 'possible' | 'weak'
  score: number
  reasons: string[]
}

/** A document that quotes no order number: a person decides where it belongs. */
export interface MatchSuggestion extends MatchDoc {
  candidates: MatchCandidate[]
}

export interface NotMatchedYet {
  documentId: string
  filename: string
  reason: string
}

export interface Matches {
  transactions: Purchase[]
  needsDecision: MatchSuggestion[]
  unmatched: MatchDoc[]
  notReady: NotMatchedYet[]
}

/** Where a figure was read: the document, page and the text itself. */
export interface Evidence {
  documentId: string
  filename: string
  lineItemId: string
  page: number
  excerpt: string
  field: string
  value: string
}

export type FindingPriority = 'high' | 'medium' | 'low'

/** A quantity difference in money: difference × the invoice's unit price, exactly, with nothing added. */
export interface AtStake {
  amount: string
  unitPrice: string
  documentId: string
  filename: string
  page: number
}

export interface Finding {
  kind: string
  priority: FindingPriority
  summary: string
  material: string
  unit: string
  /** Quantities are exact decimal text such as "92", never floating point numbers. */
  expected: string | null
  actual: string | null
  difference: string | null
  fingerprint: string
  evidence: Evidence[]
  /** What a quantity billed but not recorded as received comes to at the invoice's own unit price; null otherwise. */
  atStake: AtStake | null
  /** The saved record a person can act on; empty when findings are not being recorded. */
  discrepancyId: string
  status: DiscrepancyStatus | ''
}

/** One material's totals across the purchase's confirmed documents; null means "not on any". */
export interface ReconciliationRow {
  material: string
  unit: string
  ordered: string | null
  dispatched: string | null
  received: string | null
  invoiced: string | null
  comparable: boolean
  /** Every different wording the documents used for this material; empty when they all word it the same. */
  wordings: Wording[]
}

/** One way a material was written on paper, and the documents (with page) that wrote it that way. */
export interface Wording {
  description: string
  specification: string
  sources: { documentId: string; filename: string; page: number }[]
}

export interface OutstandingItem {
  material: string
  unit: string
  quantity: string
  /** YYYY-MM-DD, or null when no document gives a delivery date. */
  scheduled: string | null
  /** The document, page and words the date was read from; null when there is no date. */
  scheduledFrom: Evidence | null
  /** True once the promised day has passed: a person should find out whether the balance arrived. Not a shortage. */
  overdue: boolean
}

export interface WaitingDocument {
  documentId: string
  filename: string
  type: string
}

export interface PurchaseReconciliation {
  key: string
  label: string
  /** False while some documents are not confirmed: the figures cover only the confirmed ones. */
  complete: boolean
  rows: ReconciliationRow[]
  findings: Finding[]
  outstanding: OutstandingItem[]
  waiting: WaitingDocument[]
  questions: string[]
}

export interface Reconciliation {
  purchases: PurchaseReconciliation[]
}

export type DiscrepancyStatus = 'needs_review' | 'under_investigation' | 'explained' | 'resolved' | 'unable_to_determine'

export type EventType = 'detected' | 'status_changed' | 'note' | 'data_changed' | 'no_longer_found' | 'found_again'

/** One line of a discrepancy's history. */
export interface DiscrepancyEvent {
  id: string
  eventType: EventType
  fromStatus: DiscrepancyStatus | null
  toStatus: DiscrepancyStatus | null
  note: string
  createdAt: string
}

export interface DiscrepancyDetail {
  discrepancy: { id: string; status: DiscrepancyStatus; active: boolean; summary: string }
  events: DiscrepancyEvent[]
}

export interface RecentEvent extends DiscrepancyEvent {
  discrepancyId: string
  summary: string
  purchaseLabel: string
}

export interface Dashboard {
  documents: { total: number; confirmed: number; waiting: number; failed: number }
  purchases: { total: number; complete: number }
  discrepancies: {
    /** Still needing a person: needs review plus under investigation. */
    open: number
    byStatus: Record<DiscrepancyStatus, number>
    openByPriority: { high: number; medium: number; low: number }
    /** Flagged before, but the current documents no longer produce them. */
    noLongerFound: number
    /** What the open findings that carry an amount come to; total is null when none can be priced. */
    openAmount: { total: string | null; priced: number; unpriced: number }
    /** The record id of the open finding to look at first; empty when nothing is open. */
    firstOpenId: string
  }
  outstanding: number
  recent: RecentEvent[]
}

// ---- the Investigator agent ----
//
// An investigation is AI output, checked by the program. It is never evidence and never changes a finding's
// status: a person reads it and decides.

export type InvestigationStatus = 'running' | 'completed' | 'stopped_early' | 'failed' | 'interrupted'

export interface InvestigationStep {
  index: number
  /** "tool" is a tool the agent used; "note" is something about the run itself (a lost turn, a correction). */
  kind: 'tool' | 'note'
  tool?: string
  args: { document_id?: string; page?: number; query?: string }
  reason?: string
  summary: string
  error?: string
  at: string
}

export type ClaimClass = 'established_fact' | 'unresolved_question' | 'evidence_gap' | 'suggested_action'

/** Where a statement comes from, copied by the program from the record the agent was shown. */
export interface ClaimSource {
  factId: string
  /** document, program, person or earlier_ai. */
  origin: string
  documentId?: string
  filename?: string
  docType?: string
  page?: number
  quote?: string
  text?: string
}

export interface InvestigationClaim {
  classification: ClaimClass
  /** Every figure in it was put there by the program from a fact, never typed by the model. */
  text: string
  sources: ClaimSource[]
}

export interface InvestigationExposure {
  factId: string
  amount: string
  text: string
  documentId?: string
  filename?: string
  page?: number
}

export interface InvestigationRemoval {
  classification: string
  text: string
  reason: string
}

export interface InvestigationReport {
  summary: string
  claims: InvestigationClaim[]
  /** The program's own money figure for the finding; the agent did not work it out. */
  exposure?: InvestigationExposure
  examined: string[]
  removed: InvestigationRemoval[]
}

export interface Investigation {
  id: string
  discrepancyId: string
  status: InvestigationStatus
  reason: string
  model: string
  promptVersion: string
  callsUsed: number
  steps: InvestigationStep[]
  report: InvestigationReport | null
  /** True when the confirmed data has changed since the agent looked. */
  outOfDate: boolean
  createdAt: string
  finishedAt: string | null
}

export interface InvestigationList {
  investigations: Investigation[]
  /** True when this server has a model, so a person can start an investigation. */
  canStart: boolean
}
