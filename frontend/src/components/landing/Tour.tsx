import { useCallback, useEffect, useState } from 'react'
import { errorText, getPlayground, type PlaygroundInput } from '../../api/client'
import { useReducedMotion } from '../../lib/useReducedMotion'
import { useReveal } from '../../lib/useReveal'
import type { PurchaseReconciliation } from '../../types/api'

/**
 * The one purchase this tour follows (synthetic: 100 ordered, 100 dispatched, 92 received, 100 invoiced).
 * The same object is drawn on the document cards and sent to the reconciliation engine, so what the tour
 * shows as "what the documents say" and what the engine worked from cannot disagree.
 *
 * This file does no arithmetic on those figures. Every result shown (the totals, the difference, the
 * wording of the finding, the evidence) is read from the engine's answer.
 */
const INPUT: PlaygroundInput = { ordered: '100', dispatched: '100', received: '92', invoiced: '100', scheduled: '' }

type Stage = 'ordered' | 'dispatched' | 'received' | 'invoiced'

const DOCS: { stage: Stage; kind: string; number: string; from: string }[] = [
  { stage: 'ordered', kind: 'Purchase order', number: 'PO/LKP2/0143', from: 'The office' },
  { stage: 'dispatched', kind: 'Dispatch note', number: 'DN-88290', from: 'The supplier' },
  { stage: 'received', kind: 'Receiving report', number: 'GRN-LKP2-032', from: 'The store keeper' },
  { stage: 'invoiced', kind: 'Invoice', number: 'INV-2026-3351', from: 'The supplier' },
]

const STEPS = [
  { name: 'Arrive', heading: 'One purchase, four documents', body: 'The order, the dispatch note, the receiving report and the invoice. Each one is a separate piece of paper, written by a different person.' },
  { name: 'Read', heading: 'Every figure keeps its source', body: 'Each quantity is read from its page and linked to the exact words it came from. You can check it against the original.' },
  { name: 'Add up', heading: 'Totals, added exactly', body: 'The program adds ordered, dispatched, received and invoiced quantities with exact arithmetic. The language model never does the sums.' },
  { name: 'Compare', heading: 'A difference is found', body: 'Where the totals disagree, it is shown with the evidence beside it. It is a question for a person, not an accusation.' },
  { name: 'Decide', heading: 'A person decides', body: 'You record what it turned out to be. The decision and your note are kept with the finding.' },
] as const

const INTERVAL = 6500

/** "Watch it work": a short, self-playing walk through one real purchase, from four documents to a decision. */
export function Tour() {
  const [wrap, seen] = useReveal<HTMLDivElement>(0.25)
  const reduced = useReducedMotion()
  const [step, setStep] = useState(0)
  const [playing, setPlaying] = useState(true)
  const [hold, setHold] = useState(false)
  const [result, setResult] = useState<PurchaseReconciliation | null>(null)
  const [failure, setFailure] = useState('')
  const [attempt, setAttempt] = useState(0)

  // Ask the real engine once the tour is on screen (and again if the person presses "Try again").
  useEffect(() => {
    if (!seen) return
    let cancelled = false
    getPlayground(INPUT)
      .then((answer) => {
        if (cancelled) return
        setResult(answer)
        setFailure('')
      })
      .catch((error: unknown) => {
        if (!cancelled) setFailure(errorText(error))
      })
    return () => {
      cancelled = true
    }
  }, [seen, attempt])

  const go = useCallback((target: number) => setStep((target + STEPS.length) % STEPS.length), [])

  const autoplay = playing && seen && !hold && !reduced
  useEffect(() => {
    if (!autoplay) return
    const timer = setTimeout(() => go(step + 1), INTERVAL)
    return () => clearTimeout(timer)
  }, [autoplay, go, step])

  const row = result?.rows[0]
  const finding = result?.findings[0]
  // A guard against showing a mismatched answer: the engine must report back the very figures we sent.
  const matches = row !== undefined && row.ordered === INPUT.ordered && row.dispatched === INPUT.dispatched && row.received === INPUT.received && row.invoiced === INPUT.invoiced
  const ready = result !== null && matches && finding !== undefined

  return (
    <div
      className="tour"
      ref={wrap}
      onPointerEnter={() => setHold(true)}
      onPointerLeave={() => setHold(false)}
      onFocus={() => setHold(true)}
      onBlur={() => setHold(false)}
      onKeyDown={(event) => {
        if (event.key === 'ArrowRight') go(step + 1)
        if (event.key === 'ArrowLeft') go(step - 1)
      }}
    >
      <div className="tour__tabs" role="tablist" aria-label="Steps of the walk-through">
        {STEPS.map((s, i) => (
          <button
            key={s.name}
            type="button"
            role="tab"
            id={`tour-tab-${i}`}
            aria-selected={i === step}
            aria-controls="tour-panel"
            className={`tour__tab${i === step ? ' is-active' : ''}${i < step ? ' is-done' : ''}`}
            onClick={() => go(i)}
          >
            <span className="tour__tab-num">{i + 1}</span>
            <span className="tour__tab-name">{s.name}</span>
          </button>
        ))}
      </div>

      <div className="tour__stage" id="tour-panel" role="tabpanel" aria-labelledby={`tour-tab-${step}`} aria-live={autoplay ? 'off' : 'polite'}>
        <div className="tour__caption" key={`c${step}`}>
          <span className="tour__count">
            Step {step + 1} of {STEPS.length}
          </span>
          <h3>{STEPS[step].heading}</h3>
          <p>{STEPS[step].body}</p>
        </div>

        <div className="tour__scene" key={`s${step}`}>
          {(step === 0 || step === 1) && <Documents showSource={step === 1} />}
          {step === 1 && ready && (
            <ul className="tour__sources">
              {finding.evidence.map((e) => (
                <li key={e.documentId + e.field}>
                  <strong>{e.filename}</strong>, page {e.page}: <q>{e.excerpt.replace(/\s+/g, ' ')}</q>
                </li>
              ))}
            </ul>
          )}
          {(step === 2 || step === 3) && (
            <Engine ready={ready} failure={failure} waiting={seen && result === null && failure === ''} answeredWrong={result !== null && !ready && failure === ''} retry={() => setAttempt((n) => n + 1)}>
              {ready && step === 2 && <Totals row={row} />}
              {ready && step === 3 && <Finding finding={finding} />}
            </Engine>
          )}
          {step === 4 && <Decision />}
        </div>
      </div>

      <div className="tour__controls">
        <button type="button" className="carousel__btn" onClick={() => go(step - 1)} aria-label="Previous step">
          <span aria-hidden="true">←</span>
        </button>
        <button type="button" className="carousel__btn" onClick={() => go(step + 1)} aria-label="Next step">
          <span aria-hidden="true">→</span>
        </button>
        {!reduced && (
          <button type="button" className="carousel__btn carousel__btn--text" onClick={() => setPlaying((p) => !p)}>
            {playing ? 'Pause' : 'Play'}
          </button>
        )}
        <span className="tour__note">Made-up documents. The totals, the finding and the quoted lines all come from the real engine.</span>
      </div>
    </div>
  )
}

function Documents({ showSource }: { showSource: boolean }) {
  return (
    <div className="tour__docs">
      {DOCS.map((d, i) => (
        <div className="tdoc" key={d.stage} style={{ animationDelay: `${i * 140}ms` }}>
          <span className="tdoc__stamp">Synthetic</span>
          <span className="tdoc__kind">{d.kind}</span>
          <span className="tdoc__no">{d.number}</span>
          <span className="tdoc__from">{d.from}</span>
          <span className="tdoc__line">12mm reinforcement bar</span>
          <span className="tdoc__qty">
            <span className={`tdoc__value${showSource ? ' is-read' : ''}`}>{INPUT[d.stage]}</span> lengths
          </span>
          {showSource && <span className="tdoc__page">page 1</span>}
        </div>
      ))}
    </div>
  )
}

function Engine(props: { ready: boolean; failure: string; waiting: boolean; answeredWrong: boolean; retry: () => void; children: React.ReactNode }) {
  if (props.ready) return <>{props.children}</>
  return (
    <div className="tour__engine">
      {props.waiting && <p>Asking the engine…</p>}
      {props.failure !== '' && (
        <>
          <p>The live engine could not answer just now, so nothing is shown here rather than a made-up figure.</p>
          <p className="tour__detail">{props.failure}</p>
          <button type="button" className="chip" onClick={props.retry}>
            Try again
          </button>
        </>
      )}
      {props.answeredWrong && <p>The engine's answer did not match what was sent, so it is not shown.</p>}
    </div>
  )
}

/** The engine's own totals for the material. The bar heights are only a picture of those figures. */
function Totals({ row }: { row: NonNullable<PurchaseReconciliation['rows'][number]> }) {
  const values: { stage: Stage; label: string; text: string | null }[] = [
    { stage: 'ordered', label: 'Ordered', text: row.ordered },
    { stage: 'dispatched', label: 'Dispatched', text: row.dispatched },
    { stage: 'received', label: 'Received', text: row.received },
    { stage: 'invoiced', label: 'Invoiced', text: row.invoiced },
  ]
  const numbers = values.map((v) => (v.text === null ? 0 : Number(v.text)))
  const top = Math.max(1, ...numbers)
  return (
    <div className="tour__totals">
      <p className="tour__material">
        {row.material} <span>({row.unit})</span>
      </p>
      <div className="tour__bars" aria-hidden="true">
        {values.map((v, i) => (
          <div className="tour__bar" key={v.stage}>
            <span className="tour__bar-value">{v.text === null ? '—' : v.text}</span>
            <div className="tour__bar-track">
              <div className="tour__bar-fill" style={{ height: `${(numbers[i] / top) * 100}%`, animationDelay: `${i * 160}ms` }} />
            </div>
            <span className="tour__bar-label">{v.label}</span>
          </div>
        ))}
      </div>
      <p className="visually-hidden">
        {values.map((v) => `${v.label}: ${v.text ?? 'not on any document'}`).join('. ')}.
      </p>
    </div>
  )
}

function Finding({ finding }: { finding: NonNullable<PurchaseReconciliation['findings'][number]> }) {
  return (
    <div className={`tour__finding tour__finding--${finding.priority}`}>
      <p className="tour__finding-tags">
        <span className="tour__tag">Needs review</span>
        <span className="tour__tag tour__tag--soft">{finding.priority} priority</span>
      </p>
      <p className="tour__finding-summary">{finding.summary}</p>
      {finding.difference !== null && (
        <p className="tour__finding-gap">
          <span>{finding.difference}</span> {finding.unit} difference
        </p>
      )}
      <p className="tour__detail">The wording above is produced by the program from the totals. Open the demo to see the page and text behind each figure.</p>
    </div>
  )
}

const STATUSES = ['Needs review', 'Under investigation', 'Explained']

function Decision() {
  return (
    <div className="tour__decision">
      <ol className="tour__statuses">
        {STATUSES.map((s, i) => (
          <li key={s} style={{ animationDelay: `${i * 450}ms` }}>
            {s}
          </li>
        ))}
      </ol>
      <p className="tour__note-card">
        <strong>Your note, kept with the finding:</strong> “Supplier confirmed a short delivery. Credit note requested.”
      </p>
      <p className="tour__detail">An example of the kind of note a person might write. Nothing here is decided by the software.</p>
    </div>
  )
}
