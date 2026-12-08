import { Link } from 'react-router-dom'
import { getReconciliation } from '../api/client'
import { documentTypeLabel } from '../lib/documentLabels'
import { formatDay } from '../lib/format'
import { useLoad } from '../lib/useLoad'
import type { DocumentType, Evidence, Finding, PurchaseReconciliation } from '../types/api'
import { ErrorBox, Loading } from './LoadState'

interface Props {
  projectId: string
  /** Changes whenever the documents or the purchase groupings change, so the figures reload. */
  version: string
}

const PRIORITY_TEXT = { high: 'High priority', medium: 'Medium priority', low: 'Low priority' } as const

/**
 * For each purchase: what was ordered, dispatched, received and invoiced, what needs a
 * person's attention, and what is still due. Only documents a person has confirmed are counted.
 * Every finding shows the page and the text its numbers were read from.
 */
export function ReconciliationSection({ projectId, version }: Props) {
  const { load, reload } = useLoad(() => getReconciliation(projectId), [projectId, version])

  return (
    <section className="card" aria-labelledby="reconciliation-heading">
      <h2 id="reconciliation-heading">Reconciliation</h2>
      <p className="muted">
        Totals are added up exactly by the program, not by the model. Only documents you have confirmed are counted. A
        difference means "needs review": it is not a finding of fault.
      </p>

      {load.kind === 'loading' && <Loading>Reconciling…</Loading>}
      {load.kind === 'error' && <ErrorBox message={load.message} onRetry={reload} />}
      {load.kind === 'ready' &&
        (load.data.purchases.length === 0 ? (
          <p className="muted">Nothing to reconcile yet. Purchases appear once documents are read and grouped.</p>
        ) : (
          load.data.purchases.map((p) => <PurchaseResult key={p.key} projectId={projectId} p={p} />)
        ))}
    </section>
  )
}

function PurchaseResult({ projectId, p }: { projectId: string; p: PurchaseReconciliation }) {
  const nothingCounted = p.rows.length === 0
  return (
    <article className="recon">
      <h3 className="purchase__title">
        <span className="muted">Purchase</span> {p.label}{' '}
        {!p.complete && <span className="match-tag">Not complete</span>}
        {p.complete && p.findings.length === 0 && p.outstanding.length === 0 && p.questions.length === 0 && (
          <span className="match-tag match-tag--verified">Nothing to review</span>
        )}
        {p.findings.length > 0 && <span className="match-tag match-tag--conflicting">Needs review</span>}
      </h3>

      {p.waiting.length > 0 && (
        <p className="recon__waiting">
          Not counted yet, because nobody has confirmed {p.waiting.length === 1 ? 'it' : 'them'}:{' '}
          {p.waiting.map((w, i) => (
            <span key={w.documentId}>
              {i > 0 && ', '}
              <Link to={`/projects/${projectId}/documents/${w.documentId}`}>
                {documentTypeLabel(w.type as DocumentType)} ({w.filename})
              </Link>
            </span>
          ))}
          . Confirm {p.waiting.length === 1 ? 'it' : 'them'} on the review page to include {p.waiting.length === 1 ? 'it' : 'them'}.
        </p>
      )}

      {nothingCounted ? (
        <p className="muted">No confirmed document has material rows yet.</p>
      ) : (
        <div className="recon__scroll">
          <table className="recon__table">
            <thead>
              <tr>
                <th scope="col">Material</th>
                <th scope="col">Ordered</th>
                <th scope="col">Dispatched</th>
                <th scope="col">Received</th>
                <th scope="col">Invoiced</th>
              </tr>
            </thead>
            <tbody>
              {p.rows.map((r) => (
                <tr key={`${r.material}|${r.unit}`}>
                  <th scope="row">
                    {r.material}
                    <span className="muted"> ({r.unit})</span>
                  </th>
                  <Qty value={r.ordered} />
                  <Qty value={r.dispatched} />
                  <Qty value={r.received} />
                  <Qty value={r.invoiced} />
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {p.findings.length > 0 && (
        <div className="purchases__block">
          <h4>For review</h4>
          {p.findings.map((f) => (
            <FindingCard key={f.fingerprint} projectId={projectId} f={f} />
          ))}
        </div>
      )}

      {p.outstanding.length > 0 && (
        <div className="purchases__block">
          <h4>Still to be delivered</h4>
          <ul className="plain-list">
            {p.outstanding.map((o) => (
              <li key={`${o.material}|${o.unit}`}>
                {o.quantity} {o.unit} of {o.material}:{' '}
                {o.scheduled !== null
                  ? `scheduled for ${formatDay(o.scheduled)}. Not a shortage yet.`
                  : 'no delivery date is given in the documents, so it is unable to be determined whether this is late.'}
              </li>
            ))}
          </ul>
        </div>
      )}

      {p.questions.length > 0 && (
        <div className="purchases__block">
          <h4>Questions for you</h4>
          <ul className="plain-list">
            {p.questions.map((q) => (
              <li key={q}>{q}</li>
            ))}
          </ul>
        </div>
      )}
    </article>
  )
}

/** An absent total is shown as a dash, never as 0: "not on any document" is not "none". */
function Qty({ value }: { value: string | null }) {
  return value === null ? (
    <td className="recon__none" title="No confirmed document of this kind lists it">
      —
    </td>
  ) : (
    <td>{value}</td>
  )
}

function FindingCard({ projectId, f }: { projectId: string; f: Finding }) {
  return (
    <div className={`finding finding--${f.priority}`}>
      <p className="finding__head">
        <span className="match-tag">{PRIORITY_TEXT[f.priority]}</span> {f.summary}
      </p>
      {f.evidence.length > 0 && (
        <details>
          <summary>Where this comes from ({f.evidence.length})</summary>
          <ul className="finding__evidence">
            {f.evidence.map((e) => (
              <EvidenceRow key={`${e.documentId}|${e.lineItemId}|${e.field}`} projectId={projectId} e={e} />
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}

function EvidenceRow({ projectId, e }: { projectId: string; e: Evidence }) {
  return (
    <li>
      <Link to={`/projects/${projectId}/documents/${e.documentId}`}>{e.filename}</Link>, page {e.page}: {e.field}{' '}
      <strong>{e.value}</strong>
      {e.excerpt !== '' && <blockquote className="finding__excerpt">{e.excerpt}</blockquote>}
    </li>
  )
}
