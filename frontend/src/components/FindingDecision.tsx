import { useState } from 'react'
import { addDiscrepancyNote, errorText, getDiscrepancy, setDiscrepancyStatus } from '../api/client'
import { eventNote, eventText, STATUS_LABELS, STATUS_ORDER } from '../lib/discrepancyLabels'
import { formatDateTime } from '../lib/format'
import { useReadOnly } from '../lib/readOnly'
import type { DiscrepancyDetail, DiscrepancyStatus } from '../types/api'

interface Props {
  projectId: string
  discrepancyId: string
  /** The status the reconciliation reported when it was loaded. */
  initialStatus: DiscrepancyStatus
  /** Called with the new status after a person's decision is saved. */
  onSaved: (status: DiscrepancyStatus) => void
}

/**
 * What a person decided about one finding: its status, a note, and the history of both. The
 * history is read when the section is opened, and it is never edited: a change adds a line.
 */
export function FindingDecision({ projectId, discrepancyId, initialStatus, onSaved }: Props) {
  const [detail, setDetail] = useState<DiscrepancyDetail | null>(null)
  const [draftStatus, setDraftStatus] = useState<DiscrepancyStatus | null>(null)
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const readOnly = useReadOnly()

  const status = detail?.discrepancy.status ?? initialStatus
  const chosen = draftStatus ?? status
  const changesStatus = chosen !== status
  const canSave = !busy && (changesStatus || note.trim() !== '')

  async function loadHistory() {
    try {
      setDetail(await getDiscrepancy(projectId, discrepancyId))
    } catch (error) {
      setProblem(errorText(error))
    }
  }

  async function save() {
    setBusy(true)
    setProblem('')
    try {
      const saved = changesStatus
        ? await setDiscrepancyStatus(projectId, discrepancyId, chosen, note)
        : await addDiscrepancyNote(projectId, discrepancyId, note)
      setDetail(saved)
      setDraftStatus(null)
      setNote('')
      onSaved(saved.discrepancy.status)
    } catch (error) {
      setProblem(errorText(error))
    } finally {
      setBusy(false)
    }
  }

  return (
    <details
      className="decision-box"
      onToggle={(e) => {
        if (e.currentTarget.open && detail === null) void loadHistory()
      }}
    >
      <summary>{readOnly ? 'History' : 'Your decision and history'}</summary>
      {readOnly && (
        <p className="muted">This is the shared demo, so decisions are not recorded here. Make your own copy to record one.</p>
      )}
      {!readOnly && (
        <div className="decision-box__form">
          <label>
            Status{' '}
            <select value={chosen} disabled={busy} onChange={(e) => setDraftStatus(e.target.value as DiscrepancyStatus)}>
              {STATUS_ORDER.map((s) => (
                <option key={s} value={s}>
                  {STATUS_LABELS[s]}
                </option>
              ))}
            </select>
          </label>
          <label className="decision-box__note">
            <span>
              Note <span className="optional">(optional)</span>
            </span>
            <textarea
              value={note}
              rows={2}
              maxLength={2000}
              disabled={busy}
              placeholder="What you found out, who you asked, or why it is fine"
              onChange={(e) => setNote(e.target.value)}
            />
          </label>
          <button type="button" className="button button--primary button--small decision-box__save" disabled={!canSave} onClick={() => void save()}>
            {busy ? 'Saving…' : changesStatus ? 'Save status' : 'Add note'}
          </button>
        </div>
      )}
      {problem !== '' && (
        <p role="alert" className="upload__status--bad">
          {problem}
        </p>
      )}
      {detail === null && problem === '' && <p className="muted">Loading the history…</p>}
      {detail !== null && (
        <ol className="history">
          {detail.events.map((e) => (
            <li key={e.id}>
              <span className="history__when">{formatDateTime(e.createdAt)}</span> {eventText(e)}
              {eventNote(e) !== '' && <blockquote className="finding__excerpt">{eventNote(e)}</blockquote>}
            </li>
          ))}
        </ol>
      )}
    </details>
  )
}
