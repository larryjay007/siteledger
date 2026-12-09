import { useState } from 'react'
import { Link } from 'react-router-dom'
import { getReconciliation } from '../api/client'
import { STATUS_LABELS } from '../lib/discrepancyLabels'
import { documentTypeLabel } from '../lib/documentLabels'
import { formatAmount, formatDay } from '../lib/format'
import { findingAnchor } from '../lib/jump'
import { useLoad } from '../lib/useLoad'
import type { DiscrepancyStatus, DocumentType, Evidence, Finding, PurchaseReconciliation, ReconciliationRow } from '../types/api'
import { FindingDecision } from './FindingDecision'
import { InvestigationPanel } from './InvestigationPanel'
import { ErrorBox, Loading } from './LoadState'

interface Props {
  projectId: string
  /** Changes whenever the documents or the purchase groupings change, so the figures reload. */
  version: string
  /** Called after a person's status decision is saved, so the dashboard counts reload. */
  onStatusChanged: () => void
}

const PRIORITY_TEXT = { high: 'High priority', medium: 'Medium priority', low: 'Low priority' } as const

/**
 * For each purchase: what was ordered, dispatched, received and invoiced, what needs a
 * person's attention, and what is still due. Only documents a person has confirmed are counted.
 * Every finding shows the page and the text its numbers were read from.
 */
export function ReconciliationSection({ projectId, version, onStatusChanged }: Props) {
  const { load, reload } = useLoad(() => getReconciliation(projectId), [projectId, version], { keepPrevious: true })

  return (
    <section className="card" aria-labelledby="reconciliation-heading">
      <h2 id="reconciliation-heading">Reconciliation</h2>
      <p className="muted">
        Totals are added up exactly by the program, not by the model. Only documents you have confirmed are counted. A
        difference means "needs review": it is not a finding of fault.
      </p>
      <p className="muted recon__key">
        The bars under each material show its four totals, top to bottom: ordered, dispatched, received, invoiced. A dashed bar
        means no confirmed document lists it.
      </p>

      {load.kind === 'loading' && <Loading>Reconciling…</Loading>}
      {load.kind === 'error' && <ErrorBox message={load.message} onRetry={reload} />}
      {load.kind === 'ready' &&
        (load.data.purchases.length === 0 ? (
          <p className="muted">Nothing to reconcile yet. Purchases appear once documents are read and grouped.</p>
        ) : (
          load.data.purchases.map((p) => <PurchaseResult key={p.key} projectId={projectId} p={p} onStatusChanged={onStatusChanged} />)
        ))}
    </section>
  )
}

function PurchaseResult({ projectId, p, onStatusChanged }: { projectId: string; p: PurchaseReconciliation; onStatusChanged: () => void }) {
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
                <tr
                  key={`${r.material}|${r.unit}`}
                  className={p.findings.some((f) => f.material === r.material && f.unit === r.unit) ? 'recon__row--flagged' : undefined}
                >
                  <th scope="row">
                    {r.material}
                    <span className="muted"> ({r.unit})</span>
                    <RowBars row={r} />
                    <Wordings projectId={projectId} row={r} />
                  </th>
                  <Qty label="Ordered" value={r.ordered} />
                  <Qty label="Dispatched" value={r.dispatched} />
                  <Qty label="Received" value={r.received} />
                  <Qty label="Invoiced" value={r.invoiced} />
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
            <FindingCard
              key={f.fingerprint}
              projectId={projectId}
              f={f}
              row={p.rows.find((r) => r.material === f.material)}
              onStatusChanged={onStatusChanged}
            />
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
                {o.scheduled === null
                  ? 'no delivery date is given in the documents, so it is unable to be determined whether this is late.'
                  : o.overdue
                    ? `promised for ${formatDay(o.scheduled)}, and that day has passed. Needs review: find out whether it arrived. It is not called a shortage, because nothing says it will not come.`
                    : `scheduled for ${formatDay(o.scheduled)}. Not a shortage yet.`}
                {o.scheduledFrom !== null && (
                  <blockquote className="finding__excerpt">
                    <Link to={`/projects/${projectId}/documents/${o.scheduledFrom.documentId}`}>{o.scheduledFrom.filename}</Link>
                    {o.scheduledFrom.excerpt !== ''
                      ? `, page ${o.scheduledFrom.page}: ${o.scheduledFrom.excerpt.replace(/\s+/g, ' ')}`
                      : ': the date was typed in by hand, so there is no page text to show.'}
                  </blockquote>
                )}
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

const BAR_STAGES: { key: 'ordered' | 'dispatched' | 'received' | 'invoiced'; label: string }[] = [
  { key: 'ordered', label: 'Ordered' },
  { key: 'dispatched', label: 'Dispatched' },
  { key: 'received', label: 'Received' },
  { key: 'invoiced', label: 'Invoiced' },
]

/**
 * Four small bars drawn from the totals in the row, so a short delivery or an extra invoiced
 * quantity is visible at a glance. This is only a picture of the numbers beside it, which stay the
 * source of truth: a total that is on no document gets an empty dashed slot, never a bar of zero.
 */
function RowBars({ row }: { row: ReconciliationRow }) {
  const values = BAR_STAGES.map((s) => {
    const raw = row[s.key]
    const n = raw === null ? NaN : Number(raw)
    return Number.isFinite(n) && n >= 0 ? n : null
  })
  const max = Math.max(0, ...values.map((v) => v ?? 0))
  return (
    <span className="rowbars" aria-hidden="true">
      {BAR_STAGES.map((s, i) => {
        const v = values[i]
        return (
          <span key={s.key} className="rowbars__slot" title={`${s.label}: ${row[s.key] ?? 'not on any confirmed document'}`}>
            {v === null ? (
              <span className="rowbars__bar rowbars__bar--none" />
            ) : (
              <span className="rowbars__bar" style={{ ['--w' as string]: `${max === 0 ? 0 : Math.max(4, Math.round((v / max) * 100))}%`, animationDelay: `${i * 90}ms` }} />
            )}
          </span>
        )
      })}
    </span>
  )
}

/**
 * When the documents word a material differently, says which words each used. The program put them
 * together using fixed spelling and specification rules, not the model, and a person can disagree.
 */
function Wordings({ projectId, row }: { projectId: string; row: ReconciliationRow }) {
  if (row.wordings.length === 0) return null
  return (
    <details className="recon__wordings">
      <summary>Worded {row.wordings.length} ways, treated as one material</summary>
      <p className="muted">
        The program matched these by fixed rules on spelling and specification (the model is not involved). If they are not the same
        material, say so by checking the documents.
      </p>
      <ul>
        {row.wordings.map((w) => (
          <li key={`${w.description}|${w.specification}`}>
            <q>{w.description}</q>
            {w.specification !== '' && <span className="muted"> (specification: {w.specification})</span>}
            {': '}
            {w.sources.map((s, i) => (
              <span key={s.documentId}>
                {i > 0 && ', '}
                <Link to={`/projects/${projectId}/documents/${s.documentId}`}>{s.filename}</Link>, page {s.page}
              </span>
            ))}
          </li>
        ))}
      </ul>
    </details>
  )
}

/** An absent total is shown as a dash, never as 0: "not on any document" is not "none". */
function Qty({ label, value }: { label: string; value: string | null }) {
  return value === null ? (
    <td className="recon__none" data-label={label} title="No confirmed document of this kind lists it">
      —
    </td>
  ) : (
    <td data-label={label}>{value}</td>
  )
}

function FindingCard({ projectId, f, row, onStatusChanged }: { projectId: string; f: Finding; row?: ReconciliationRow; onStatusChanged: () => void }) {
  // The status a person last saved here; until then, what the server reported.
  const [saved, setSaved] = useState<DiscrepancyStatus | null>(null)
  const status = saved ?? (f.status === '' ? null : f.status)
  const decided = status !== null && status !== 'needs_review' && status !== 'under_investigation'
  return (
    <div
      id={f.discrepancyId !== '' ? findingAnchor(f.discrepancyId) : undefined}
      tabIndex={-1}
      className={`finding finding--${f.priority}${decided ? ' finding--decided' : ''}`}
    >
      <p className="finding__head">
        <span className="match-tag">{PRIORITY_TEXT[f.priority]}</span>
        {status !== null && <span className={`match-tag match-tag--status-${status}`}>{STATUS_LABELS[status]}</span>} {f.summary}
      </p>
      {f.difference !== null && f.expected !== null && f.actual !== null && (
        <p className="finding__figures">
          <span className="finding__figure">
            <span className="finding__figure-label">{f.kind === 'amount_mismatch' ? 'Quantity × price' : 'One document says'}</span>
            <span className="finding__figure-value">{f.expected}</span>
          </span>
          <span className="finding__figure">
            <span className="finding__figure-label">{f.kind === 'amount_mismatch' ? 'Line total printed' : 'Another says'}</span>
            <span className="finding__figure-value">{f.actual}</span>
          </span>
          <span className="finding__figure finding__figure--gap">
            <span className="finding__figure-label">Difference</span>
            <span className="finding__figure-value">
              {f.difference}
              {f.unit !== '' && <span className="finding__figure-unit"> {f.unit}</span>}
            </span>
          </span>
        </p>
      )}
      {f.atStake !== null && f.difference !== null && (
        <p className="finding__amount">
          At the invoice's own unit price of <strong>{formatAmount(f.atStake.unitPrice)}</strong> (
          <Link to={`/projects/${projectId}/documents/${f.atStake.documentId}`}>{f.atStake.filename}</Link>, page {f.atStake.page}), {f.difference}{' '}
          {f.unit} come to <strong>{formatAmount(f.atStake.amount)}</strong>. That is the price times the difference, with nothing else added.
        </p>
      )}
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
      <InvestigationPanel projectId={projectId} finding={f} row={row} />
      {f.discrepancyId !== '' && status !== null && (
        <FindingDecision
          projectId={projectId}
          discrepancyId={f.discrepancyId}
          initialStatus={status}
          onSaved={(next) => {
            setSaved(next)
            onStatusChanged()
          }}
        />
      )}
    </div>
  )
}

function EvidenceRow({ projectId, e }: { projectId: string; e: Evidence }) {
  return (
    <li>
      <Link to={`/projects/${projectId}/documents/${e.documentId}`}>{e.filename}</Link>, page {e.page}: {e.field}{' '}
      <strong>{e.value}</strong>
      {e.excerpt !== '' && (
        <blockquote className="finding__excerpt">
          <MarkedExcerpt excerpt={e.excerpt} value={e.value} />
        </blockquote>
      )}
    </li>
  )
}

/**
 * Shows the quoted line with the value highlighted, but only when that value appears exactly once
 * as a whole number in the line. If it could be read two ways, nothing is highlighted, so the
 * highlight never points at the wrong figure.
 */
function MarkedExcerpt({ excerpt, value }: { excerpt: string; value: string }) {
  if (value === '') return <>{excerpt}</>
  const escaped = value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const pattern = new RegExp(`(?<![\\d.,])${escaped}(?![\\d]|[.,]\\d)`, 'g')
  const hits = [...excerpt.matchAll(pattern)]
  if (hits.length !== 1) return <>{excerpt}</>
  const at = hits[0].index
  return (
    <>
      {excerpt.slice(0, at)}
      <mark className="finding__mark">{value}</mark>
      {excerpt.slice(at + value.length)}
    </>
  )
}
