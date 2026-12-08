import { getDashboard } from '../api/client'
import { eventNote, eventText } from '../lib/discrepancyLabels'
import { formatDateTime } from '../lib/format'
import { useLoad } from '../lib/useLoad'
import type { Dashboard } from '../types/api'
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
  const { load, reload } = useLoad(() => getDashboard(projectId), [projectId, version])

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
  const decided = d.discrepancies.byStatus.explained + d.discrepancies.byStatus.resolved + d.discrepancies.byStatus.unable_to_determine
  const p = d.discrepancies.openByPriority
  return (
    <>
      <div className="tiles">
        <Tile
          label="Documents confirmed"
          value={`${d.documents.confirmed} of ${d.documents.total}`}
          hint={d.documents.waiting > 0 ? `${d.documents.waiting} read, waiting for you` : d.documents.failed > 0 ? `${d.documents.failed} could not be read` : 'All read documents are confirmed'}
        />
        <Tile label="Purchases complete" value={`${d.purchases.complete} of ${d.purchases.total}`} hint="Every document confirmed" />
        <Tile
          label="Needs your attention"
          value={String(d.discrepancies.open)}
          emphasis={d.discrepancies.open > 0}
          hint={d.discrepancies.open === 0 ? 'Nothing open' : `${p.high} high, ${p.medium} medium, ${p.low} low`}
        />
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

function Tile(props: { label: string; value: string; hint: string; emphasis?: boolean }) {
  return (
    <div className={`tile${props.emphasis === true ? ' tile--attention' : ''}`}>
      <p className="tile__value">{props.value}</p>
      <p className="tile__label">{props.label}</p>
      <p className="tile__hint">{props.hint}</p>
    </div>
  )
}
