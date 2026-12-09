import { getDashboard } from '../api/client'
import { eventNote, eventText } from '../lib/discrepancyLabels'
import { formatAmount, formatDateTime } from '../lib/format'
import { findingAnchor, jumpTo } from '../lib/jump'
import { useReadOnly } from '../lib/readOnly'
import { useLoad } from '../lib/useLoad'
import type { Dashboard } from '../types/api'
import { AnimatedNumber } from './AnimatedNumber'
import { ErrorBox, Loading } from './LoadState'

interface Props {
  projectId: string
  /** Changes whenever documents, groupings or decisions change, so the counts reload. */
  version: string
}

/**
 * The project at a glance. Every number is counted from the saved records on each load, never
 * kept as a separate figure that could drift from them.
 */
export function DashboardSection({ projectId, version }: Props) {
  const { load, reload } = useLoad(() => getDashboard(projectId), [projectId, version], { keepPrevious: true })

  return (
    <section className="card" aria-labelledby="dashboard-heading">
      <h2 id="dashboard-heading">At a glance</h2>
      {load.kind === 'loading' && <Loading>Counting…</Loading>}
      {load.kind === 'error' && <ErrorBox message={load.message} onRetry={reload} />}
      {load.kind === 'ready' && <Counts d={load.data} />}
    </section>
  )
}

function Counts({ d }: { d: Dashboard }) {
  const readOnly = useReadOnly()
  const step = nextStep(d, readOnly)
  const first = d.discrepancies.firstOpenId
  const anchor = first !== '' ? findingAnchor(first) : ''
  const decided = d.discrepancies.byStatus.explained + d.discrepancies.byStatus.resolved + d.discrepancies.byStatus.unable_to_determine
  const p = d.discrepancies.openByPriority
  return (
    <>
      <p className="nextstep">
        <strong>Next:</strong> {step.text}
        {step.opensFindings && anchor !== '' && (
          <>
            {' '}
            <a href={`#${anchor}`} onClick={(e) => jumpTo(anchor, e)}>
              Go to the first one
            </a>
          </>
        )}
      </p>
      <div className="tiles">
        <Tile
          label="Documents confirmed"
          value={`${d.documents.confirmed} of ${d.documents.total}`}
          hint={d.documents.waiting > 0 ? `${d.documents.waiting} read, waiting for you` : d.documents.failed > 0 ? `${d.documents.failed} could not be read` : 'All read documents are confirmed'}
        />
        <Tile label="Purchases complete" value={`${d.purchases.complete} of ${d.purchases.total}`} hint="Every document confirmed" />
        <Tile
          label="Needs your attention"
          href={anchor !== '' ? anchor : undefined}
          value={String(d.discrepancies.open)}
          emphasis={d.discrepancies.open > 0}
          hint={d.discrepancies.open === 0 ? 'Nothing open' : `${p.high} high, ${p.medium} medium, ${p.low} low`}
        />
        {d.discrepancies.openAmount.total !== null && (
          <Tile
            label="Open amount"
            plain
            value={formatAmount(d.discrepancies.openAmount.total)}
            hint={`Billed, not recorded as received: ${d.discrepancies.openAmount.priced} ${d.discrepancies.openAmount.priced === 1 ? 'finding' : 'findings'} at the invoices' own prices, before tax${
              d.discrepancies.openAmount.unpriced > 0 ? `. ${d.discrepancies.openAmount.unpriced} other open ${d.discrepancies.openAmount.unpriced === 1 ? 'finding has' : 'findings have'} no amount.` : ''
            }`}
          />
        )}
        <Tile label="Still to be delivered" value={String(d.outstanding)} hint="Balances with a delivery still due" />
        <Tile label="Decided" value={String(decided)} hint="Explained, resolved or unable to determine" />
      </div>
      {d.discrepancies.noLongerFound > 0 && (
        <p className="muted">
          {d.discrepancies.noLongerFound} earlier {d.discrepancies.noLongerFound === 1 ? 'finding is' : 'findings are'} no longer produced by the
          documents. Your notes are kept in its history.
        </p>
      )}
      {d.recent.length > 0 && (
        <div className="purchases__block">
          <h3>Recent activity</h3>
          <ul className="activity">
            {d.recent.map((e) => (
              <li key={e.id}>
                <span className="history__when">{formatDateTime(e.createdAt)}</span> <strong>{e.purchaseLabel}</strong>: {eventText(e)}
                {eventNote(e) !== '' && <span className="muted"> — {eventNote(e).length > 120 ? `${eventNote(e).slice(0, 120)}…` : eventNote(e)}</span>}
              </li>
            ))}
          </ul>
        </div>
      )}
    </>
  )
}

/** What the person should do now, in one sentence, worked out from the counts. */
function nextStep(d: Dashboard, readOnly: boolean): { text: string; opensFindings: boolean } {
  const text = (t: string) => ({ text: t, opensFindings: false })
  const reading = d.documents.total - d.documents.confirmed - d.documents.waiting - d.documents.failed
  if (d.documents.failed > 0) {
    return text(`${d.documents.failed} ${d.documents.failed === 1 ? 'document' : 'documents'} could not be read. Open ${d.documents.failed === 1 ? 'it' : 'each'} in the list below to see why and try again.`)
  }
  if (reading > 0) return text(`${reading} ${reading === 1 ? 'document is' : 'documents are'} being read. This page updates by itself.`)
  if (d.documents.waiting > 0) {
    return text(`${d.documents.waiting} ${d.documents.waiting === 1 ? 'document is' : 'documents are'} read and waiting for you. Check each against its page, then confirm.`)
  }
  if (d.discrepancies.open > 0) {
    const what = `${d.discrepancies.open} ${d.discrepancies.open === 1 ? 'finding needs' : 'findings need'} your attention. Open each to see where the numbers came from`
    return {
      text: readOnly ? `${what}. This is the shared demo, so decisions are not recorded here: make your own copy to record one.` : `${what}, then record what you decided.`,
      opensFindings: true,
    }
  }
  return text('Everything confirmed has been compared and nothing needs your attention.')
}

/**
 * A figure tile. Counts of things count up; a money amount is shown as it is (plain), because counting up
 * each run of digits would turn "76,000.00" into "76,0.0".
 */
function Tile(props: { label: string; value: string; hint: string; emphasis?: boolean; plain?: boolean; href?: string }) {
  const body = (
    <>
      <p className="tile__value">
        {props.plain === true ? props.value : <AnimatedNumber text={props.value} />}
      </p>
      <p className="tile__label">{props.label}</p>
      <p className="tile__hint">{props.hint}</p>
    </>
  )
  const className = `tile${props.emphasis === true ? ' tile--attention' : ''}`
  // A tile with somewhere to go is one link around the whole tile, so it is easy to hit on a phone.
  return props.href !== undefined ? (
    <a className={`${className} tile--link`} href={`#${props.href}`} onClick={(e) => jumpTo(props.href as string, e)}>
      {body}
    </a>
  ) : (
    <div className={className}>{body}</div>
  )
}
