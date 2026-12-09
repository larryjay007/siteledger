import { useState } from 'react'
import { Link } from 'react-router-dom'
import { decideMatch, errorText, getMatches, undoMatchDecision } from '../api/client'
import { documentTypeLabel } from '../lib/documentLabels'
import { useReadOnly } from '../lib/readOnly'
import { useLoad } from '../lib/useLoad'
import type { DocumentRecord, MatchCandidate, MatchDoc, MatchLink, Matches, Purchase } from '../types/api'
import { ErrorBox, Loading } from './LoadState'

interface Props {
  projectId: string
  documents: DocumentRecord[]
  /** Called after a decision is saved or undone, so other figures built on the grouping reload. */
  onChanged: () => void
}

/**
 * Which documents belong to the same purchase, and why. Documents that print the same order
 * number are grouped by themselves. A document that quotes nothing (an invoice without an
 * order number) is only ever suggested: a person confirms it or says "not this one".
 */
export function PurchasesSection({ projectId, documents, onChanged }: Props) {
  // Reload when a document is added, finished reading or re-typed.
  const signature = documents.map((d) => `${d.id}:${d.status}:${d.docType ?? ''}`).join('|')
  const token = `${projectId}:${signature}`
  const { load, reload } = useLoad(() => getMatches(projectId), [projectId, signature])

  // After a decision the server returns the new picture; it is shown until the documents change.
  const [decided, setDecided] = useState<{ token: string; view: Matches } | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const [problem, setProblem] = useState('')
  const readOnly = useReadOnly()

  const view = decided !== null && decided.token === token ? decided.view : load.kind === 'ready' ? load.data : null

  async function run(id: string, action: () => Promise<Matches>) {
    setBusy(id)
    setProblem('')
    try {
      setDecided({ token, view: await action() })
      onChanged()
    } catch (error) {
      setProblem(errorText(error))
    } finally {
      setBusy(null)
    }
  }

  return (
    <section className="card" aria-labelledby="purchases-heading">
      <h2 id="purchases-heading">Purchases</h2>
      <p className="muted">
        Documents that belong together, grouped by the numbers printed on them. Nothing is merged on a guess: when a
        document quotes no order number, you decide.
      </p>

      {view === null && load.kind === 'loading' && <Loading>Matching the documents…</Loading>}
      {view === null && load.kind === 'error' && <ErrorBox message={load.message} onRetry={reload} />}
      {problem !== '' && (
        <p role="alert" className="upload__status--bad">
          {problem}
        </p>
      )}

      {view !== null && (
        <>
          {view.needsDecision.length > 0 && (
            <div className="purchases__block">
              <h3>Needs your decision</h3>
              {view.needsDecision.map((s) => (
                <div className="decision" key={s.documentId}>
                  <p className="decision__title">
                    <DocLink projectId={projectId} doc={s} /> quotes no order number, so it is not placed yet.
                  </p>
                  {splitCandidates(s.candidates).map((group) => {
                    const rows = group.candidates.map((c) => (
                      <CandidateRow
                        key={c.transactionKey}
                        candidate={c}
                        many={s.candidates.length > 1}
                        busy={busy === `${s.documentId}|${c.transactionKey}`}
                        disabled={busy !== null || readOnly}
                        onYes={() => run(`${s.documentId}|${c.transactionKey}`, () => decideMatch(projectId, s.documentId, c.transactionKey, 'confirmed'))}
                        onNo={() => run(`${s.documentId}|${c.transactionKey}`, () => decideMatch(projectId, s.documentId, c.transactionKey, 'rejected'))}
                      />
                    ))
                    return group.collapsed ? (
                      <details key="others" className="decision__others">
                        <summary>
                          Other purchases it could be ({group.candidates.length}), each a weaker fit
                        </summary>
                        {rows}
                      </details>
                    ) : (
                      <div key="best">{rows}</div>
                    )
                  })}
                </div>
              ))}
            </div>
          )}

          {view.transactions.length === 0 && view.needsDecision.length === 0 && (
            <p className="muted">
              No purchases yet. They appear once documents have been read and their type chosen.
            </p>
          )}

          {view.transactions.map((p) => (
            <PurchaseCard
              key={p.key}
              projectId={projectId}
              purchase={p}
              busy={busy}
              onUndo={(doc) => run(`undo|${doc.documentId}`, () => undoMatchDecision(projectId, doc.documentId, p.key))}
            />
          ))}

          {(view.unmatched.length > 0 || view.notReady.length > 0) && (
            <div className="purchases__block">
              <h3>Not placed yet</h3>
              <ul className="plain-list">
                {view.unmatched.map((d) => (
                  <li key={d.documentId}>
                    <DocLink projectId={projectId} doc={d} />:{' '}
                    {d.note ?? 'nothing links it to a purchase. Check its order number on the review page.'}
                  </li>
                ))}
                {view.notReady.map((n) => (
                  <li key={n.documentId}>
                    <Link to={`/projects/${projectId}/documents/${n.documentId}`}>{n.filename}</Link>: {n.reason}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </>
      )}
    </section>
  )
}

function DocLink({ projectId, doc }: { projectId: string; doc: MatchDoc }) {
  const what = doc.type === '' ? 'Document' : documentTypeLabel(doc.type)
  return (
    <Link to={`/projects/${projectId}/documents/${doc.documentId}`}>
      {what}
      {doc.reference !== '' ? ` ${doc.reference}` : ''}
    </Link>
  )
}

/**
 * A clear best fit is shown on its own, with the weaker ones tucked away. When nothing stands
 * out (several purchases fit equally well, so none is "likely") they are all shown, because
 * the person has to look at each.
 */
function splitCandidates(all: MatchCandidate[]): { collapsed: boolean; candidates: MatchCandidate[] }[] {
  const likely = all.filter((c) => c.strength === 'possible')
  const rest = all.filter((c) => c.strength !== 'possible')
  if (likely.length === 0) return [{ collapsed: false, candidates: all }]
  return rest.length > 0
    ? [
        { collapsed: false, candidates: likely },
        { collapsed: true, candidates: rest },
      ]
    : [{ collapsed: false, candidates: likely }]
}

function strengthText(c: MatchCandidate, many: boolean): string {
  if (c.strength === 'possible') return 'Likely match'
  return many ? 'Could also be' : 'Weak match'
}

function CandidateRow(props: {
  candidate: MatchCandidate
  many: boolean
  busy: boolean
  disabled: boolean
  onYes: () => void
  onNo: () => void
}) {
  const { candidate: c } = props
  return (
    <div className={`candidate candidate--${c.strength}`}>
      <p className="candidate__head">
        <strong>{c.transactionLabel}</strong> <span className="match-tag">{strengthText(c, props.many)}</span>
      </p>
      <details>
        <summary>Why this is suggested</summary>
        <ul>
          {c.reasons.map((r) => (
            <li key={r}>{r}</li>
          ))}
        </ul>
      </details>
      <div className="candidate__actions">
        <button type="button" className="button button--primary button--small" disabled={props.disabled} onClick={props.onYes}>
          {props.busy ? 'Saving…' : 'Yes, it belongs here'}
        </button>
        <button type="button" className="button button--secondary button--small" disabled={props.disabled} onClick={props.onNo}>
          No, not this one
        </button>
      </div>
    </div>
  )
}

function linkText(l: MatchLink): string {
  switch (l.strength) {
    case 'strong':
      return 'Linked by the numbers printed on it'
    case 'confirmed':
      return 'You confirmed this'
    case 'conflicting':
      return 'Check: something does not agree'
  }
}

function PurchaseCard(props: { projectId: string; purchase: Purchase; busy: string | null; onUndo: (doc: MatchLink) => void }) {
  const { purchase: p } = props
  const readOnly = useReadOnly()
  return (
    <article className="purchase">
      <h3 className="purchase__title">
        <span className="muted">Purchase</span> {p.label}
      </h3>
      <ul className="purchase__docs">
        {p.documents.map((d) => (
          <li key={d.documentId} className={`purchase__doc purchase__doc--${d.strength}`}>
            <div>
              <DocLink projectId={props.projectId} doc={d} />{' '}
              <span className={`match-tag match-tag--${d.strength}`}>{linkText(d)}</span>
              {d.verified && <span className="match-tag match-tag--verified">Verified</span>}
            </div>
            <details>
              <summary>Why</summary>
              <ul>
                {d.reasons.map((r) => (
                  <li key={r}>{r}</li>
                ))}
              </ul>
            </details>
            {d.basis === 'confirmed' && !readOnly && (
              <button type="button" className="link-button" disabled={props.busy !== null} onClick={() => props.onUndo(d)}>
                Undo
              </button>
            )}
          </li>
        ))}
      </ul>
    </article>
  )
}
