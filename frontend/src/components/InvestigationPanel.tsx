import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { errorText, getInvestigation, listInvestigations, startInvestigation } from '../api/client'
import { formatAmount, formatDateTime } from '../lib/format'
import { useReadOnly } from '../lib/readOnly'
import { useLoad } from '../lib/useLoad'
import type {
  ClaimClass,
  Finding,
  Investigation,
  InvestigationClaim,
  InvestigationReport,
  InvestigationStep,
  ReconciliationRow,
} from '../types/api'

const POLL_MS = 1000

const SECTIONS: { cls: ClaimClass; title: string }[] = [
  { cls: 'established_fact', title: 'What the records establish' },
  { cls: 'unresolved_question', title: 'Still unexplained' },
  { cls: 'evidence_gap', title: 'Evidence the records do not contain' },
  { cls: 'suggested_action', title: 'Worth checking next' },
]

const TOOL_TEXT: Record<string, string> = {
  get_finding: 'Read the finding',
  get_purchase: 'Read the purchase',
  get_document: 'Opened a document',
  read_page: 'Read a page',
  search_documents: 'Searched the documents',
  get_history: 'Looked at the history',
}

interface Props {
  projectId: string
  finding: Finding
  /** The program's totals for this finding's material, for the picture of where the figures part. */
  row?: ReconciliationRow
}

/**
 * The Investigator: an AI assistant that looks through a project's records with read-only tools and
 * reports what they establish and what they leave open. It changes nothing and decides nothing. Every
 * figure and quotation in its report was checked by the program against the documents.
 */
export function InvestigationPanel({ projectId, finding, row }: Props) {
  const readOnly = useReadOnly()
  const discrepancyId = finding.discrepancyId
  const { load, refresh } = useLoad(() => listInvestigations(projectId, discrepancyId), [projectId, discrepancyId])
  // The investigation started or followed on this screen. It wins over the stored list until the list is read again.
  const [live, setLive] = useState<Investigation | null>(null)
  const [starting, setStarting] = useState(false)
  const [problem, setProblem] = useState('')

  const stored = load.kind === 'ready' ? (load.data.investigations[0] ?? null) : null
  const current = live ?? stored
  const canStart = load.kind === 'ready' && load.data.canStart
  const loaded = load.kind !== 'loading'

  // While one runs, ask again every second: each step is saved the moment it happens.
  const runningId = current?.status === 'running' ? current.id : null
  useEffect(() => {
    if (runningId === null) return
    let cancelled = false
    const timer = window.setTimeout(async () => {
      try {
        const next = await getInvestigation(projectId, runningId)
        if (cancelled) return
        setLive(next)
        if (next.status !== 'running') refresh()
      } catch (error) {
        if (!cancelled) setProblem(errorText(error))
      }
    }, POLL_MS)
    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [projectId, runningId, current, refresh])

  async function start() {
    setStarting(true)
    setProblem('')
    try {
      setLive(await startInvestigation(projectId, discrepancyId))
    } catch (error) {
      setProblem(errorText(error))
    } finally {
      setStarting(false)
    }
  }

  if (discrepancyId === '' || !loaded) return null
  const running = current?.status === 'running'
  const mayStart = canStart && !readOnly && !running
  if (current === null && !mayStart && problem === '' && !readOnly) return null

  return (
    <section className="invest" aria-label="Investigation">
      <div className="invest__head">
        <h4>
          Investigator <span className="match-tag">AI</span>
        </h4>
        {mayStart && (
          <button type="button" className="button" onClick={() => void start()} disabled={starting}>
            {starting ? 'Starting…' : current === null ? 'Investigate this finding' : 'Investigate again'}
          </button>
        )}
      </div>
      <p className="muted invest__note">
        An AI assistant looked through this project's records using read-only tools. It changes nothing and decides nothing. The program
        checked every figure and quotation below against the documents. A person still decides.
      </p>
      {problem !== '' && (
        <p className="form-error" role="alert">
          {problem}
        </p>
      )}
      {current === null && readOnly && (
        <p className="muted">Nobody has run an investigation on this finding yet. Make your own copy of the demo to run one.</p>
      )}
      {row !== undefined && current !== null && <EvidenceMap row={row} finding={finding} />}
      {current !== null && <InvestigationView projectId={projectId} inv={current} />}
    </section>
  )
}

function InvestigationView({ projectId, inv }: { projectId: string; inv: Investigation }) {
  return (
    <div className="invest__body">
      {inv.outOfDate && (
        <p className="invest__stale" role="status">
          <strong>Out of date.</strong> The confirmed documents have changed since this was run, so it may describe records that no longer
          say this.
        </p>
      )}
      {inv.status === 'running' && (
        <p className="invest__running" role="status">
          Investigating… the steps below are what it has actually done so far.
        </p>
      )}
      {(inv.status === 'stopped_early' || inv.status === 'failed' || inv.status === 'interrupted') && (
        <p className="invest__stopped" role="status">
          <strong>{inv.status === 'failed' ? 'This investigation could not run.' : 'This investigation stopped early.'}</strong> {inv.reason}
          {inv.status === 'stopped_early' && ' What it did is shown, but it is not a complete investigation.'}
        </p>
      )}
      <Timeline steps={inv.steps} />
      {inv.report !== null && <Report projectId={projectId} report={inv.report} />}
      <p className="muted invest__meta">
        {inv.status === 'running' ? 'Started' : 'Run'} {formatDateTime(inv.createdAt)}
        {inv.model !== '' && ` · model ${inv.model}`}
        {inv.callsUsed > 0 && ` · ${inv.callsUsed} model ${inv.callsUsed === 1 ? 'call' : 'calls'}`}
      </p>
    </div>
  )
}

function describeArgs(s: InvestigationStep): string {
  const parts: string[] = []
  if (s.args.query) parts.push(`“${s.args.query}”`)
  if (s.args.page) parts.push(`page ${s.args.page}`)
  return parts.join(', ')
}

function Timeline({ steps }: { steps: InvestigationStep[] }) {
  if (steps.length === 0) return null
  return (
    <details className="invest__timeline" open>
      <summary>What it did ({steps.length} steps)</summary>
      <ol>
        {steps.map((s) => (
          <li key={s.index} className={s.error ? 'invest__step invest__step--error' : s.kind === 'note' ? 'invest__step invest__step--note' : 'invest__step'}>
            {s.kind === 'tool' ? (
              <>
                <span className="invest__tool">{TOOL_TEXT[s.tool ?? ''] ?? s.tool}</span>
                {describeArgs(s) !== '' && <span className="muted"> ({describeArgs(s)})</span>}
                {s.reason && <span className="invest__why"> Why: {s.reason}</span>}
                <span className="invest__result">{s.error ? `Not done: ${s.error}` : s.summary}</span>
              </>
            ) : (
              <span className="invest__result">{s.summary}</span>
            )}
          </li>
        ))}
      </ol>
    </details>
  )
}

function Report({ projectId, report }: { projectId: string; report: InvestigationReport }) {
  return (
    <div className="invest__report">
      <p className="invest__summary">{report.summary}</p>
      {SECTIONS.map(({ cls, title }) => {
        const claims = report.claims.filter((c) => c.classification === cls)
        if (claims.length === 0) return null
        return (
          <div key={cls} className="invest__section">
            <h5>{title}</h5>
            <ul>
              {claims.map((c, i) => (
                <Claim key={i} projectId={projectId} claim={c} />
              ))}
            </ul>
          </div>
        )
      })}
      {report.exposure && (
        <p className="invest__exposure">
          <strong>Money at stake:</strong> {formatAmount(report.exposure.amount)}. This is the program's own figure, not the assistant's:{' '}
          {report.exposure.text}
          {report.exposure.filename && (
            <>
              {' '}
              (<Link to={`/projects/${projectId}/documents/${report.exposure.documentId}`}>{report.exposure.filename}</Link>, page{' '}
              {report.exposure.page})
            </>
          )}
          .
        </p>
      )}
      {report.examined.length > 0 && (
        <details>
          <summary>What it looked at ({report.examined.length})</summary>
          <ul className="plain-list">
            {report.examined.map((e, i) => (
              <li key={i}>{e}</li>
            ))}
          </ul>
        </details>
      )}
      {report.removed.length > 0 && (
        <details className="invest__removed">
          <summary>
            {report.removed.length} {report.removed.length === 1 ? 'statement was' : 'statements were'} removed by the program's checks
          </summary>
          <p className="muted">These did not pass, so they are not part of the report above. The reason is shown for each.</p>
          <ul className="plain-list">
            {report.removed.map((r, i) => (
              <li key={i}>
                “{r.text}” <span className="muted">Removed because {r.reason}.</span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}

function Claim({ projectId, claim }: { projectId: string; claim: InvestigationClaim }) {
  const docs = claim.sources.filter((s) => s.origin === 'document' && s.filename)
  const others = claim.sources.filter((s) => !(s.origin === 'document' && s.filename))
  return (
    <li>
      {claim.text}
      {claim.sources.length > 0 && (
        <details className="invest__sources">
          <summary>Where this comes from</summary>
          <ul className="plain-list">
            {docs.map((s) => (
              <li key={s.factId}>
                <Link to={`/projects/${projectId}/documents/${s.documentId}`}>{s.filename}</Link>
                {s.page ? `, page ${s.page}` : ''}
                {s.quote && <blockquote className="finding__excerpt">{s.quote}</blockquote>}
              </li>
            ))}
            {others.map((s) => (
              <li key={s.factId} className="muted">
                {s.origin === 'person' ? 'Recorded by a person: ' : s.origin === 'program' ? 'Worked out by the program: ' : ''}
                {s.text}
              </li>
            ))}
          </ul>
        </details>
      )}
    </li>
  )
}

const STAGES: { key: 'ordered' | 'dispatched' | 'received' | 'invoiced'; label: string }[] = [
  { key: 'ordered', label: 'Ordered' },
  { key: 'dispatched', label: 'Dispatched' },
  { key: 'received', label: 'Received' },
  { key: 'invoiced', label: 'Invoiced' },
]

/**
 * The four totals the program added up, side by side, with a mark between each pair saying whether the two
 * are the same. It only compares the program's exact figures; it works out nothing and is not from the
 * assistant. It shows where the figures part.
 */
function EvidenceMap({ row, finding }: { row: ReconciliationRow; finding: Finding }) {
  return (
    <div className="invest__map" role="group" aria-label={`Where the figures for ${finding.material} part`}>
      {STAGES.map((s, i) => {
        const value = row[s.key]
        const prev = i > 0 ? row[STAGES[i - 1].key] : null
        const same = i > 0 && value !== null && prev !== null ? value === prev : null
        return (
          <div key={s.key} className="invest__map-item">
            {i > 0 && (
              <span
                className={`invest__map-link${same === false ? ' invest__map-link--differs' : ''}`}
                title={same === null ? 'One of the two is not on any confirmed document' : same ? 'The same' : 'Different'}
                aria-label={same === null ? 'cannot compare' : same ? 'same as' : 'differs from'}
              >
                {same === null ? '?' : same ? '=' : '≠'}
              </span>
            )}
            <div className={`invest__box${value === null ? ' invest__box--none' : ''}`}>
              <span className="invest__box-label">{s.label}</span>
              <span className="invest__box-value">{value ?? '—'}</span>
              {value !== null && row.unit !== '' && <span className="invest__box-unit">{row.unit}</span>}
            </div>
          </div>
        )
      })}
    </div>
  )
}
