import { useEffect, useState } from 'react'
import { errorText, getPlayground, type PlaygroundInput } from '../../api/client'
import { useReducedMotion } from '../../lib/useReducedMotion'
import type { PurchaseReconciliation } from '../../types/api'

type Field = 'ordered' | 'dispatched' | 'received' | 'invoiced'

const FIELDS: { key: Field; label: string; optional: boolean }[] = [
  { key: 'ordered', label: 'Ordered', optional: false },
  { key: 'dispatched', label: 'Dispatched', optional: true },
  { key: 'received', label: 'Received', optional: true },
  { key: 'invoiced', label: 'Invoiced', optional: true },
]

/** A delivery promised two weeks from the visitor's today, so the example is never already late. */
function inTwoWeeks(): string {
  const d = new Date()
  d.setDate(d.getDate() + 14)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`
}

const PRESETS: { name: string; input: PlaygroundInput }[] = [
  { name: 'Everything agrees', input: { ordered: '100', dispatched: '100', received: '100', invoiced: '100', scheduled: '' } },
  { name: 'Received less', input: { ordered: '100', dispatched: '100', received: '92', invoiced: '100', scheduled: '' } },
  { name: 'Delivery in two parts', input: { ordered: '100', dispatched: '60', received: '60', invoiced: '60', scheduled: inTwoWeeks() } },
  { name: 'No invoice yet', input: { ordered: '100', dispatched: '100', received: '100', invoiced: '', scheduled: '' } },
]

const VALID = /^\d{1,7}(\.\d{1,4})?$/

function validate(input: PlaygroundInput): string {
  for (const f of FIELDS) {
    const v = input[f.key]
    if (v === '' && f.optional) continue
    if (!VALID.test(v)) return `${f.label}: type a plain number such as 92${f.optional ? ', or leave it empty for no document' : ''}.`
  }
  return ''
}

/**
 * "Try it yourself": four quantities go to the real reconciliation engine on the server and its answer
 * is shown. Nothing typed here is saved, and the documents are made up.
 */
export function Playground() {
  const [input, setInput] = useState<PlaygroundInput>(PRESETS[1].input)
  const [result, setResult] = useState<PurchaseReconciliation | null>(null)
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  const reduced = useReducedMotion()
  const problem = validate(input)

  useEffect(() => {
    if (problem !== '') return
    let cancelled = false
    const timer = setTimeout(() => {
      setBusy(true)
      getPlayground(input)
        .then((answer) => {
          if (cancelled) return
          setResult(answer)
          setFailure('')
        })
        .catch((error: unknown) => {
          if (!cancelled) setFailure(errorText(error))
        })
        .finally(() => {
          if (!cancelled) setBusy(false)
        })
    }, 280)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [input, problem])

  const set = (key: keyof PlaygroundInput, value: string) => setInput((previous) => ({ ...previous, [key]: value }))
  const nudge = (key: Field, delta: number) => {
    const current = Number(input[key])
    if (!Number.isFinite(current)) return
    set(key, String(Math.max(0, Math.round((current + delta) * 10000) / 10000)))
  }

  const numbers = FIELDS.map((f) => (VALID.test(input[f.key]) ? Number(input[f.key]) : 0))
  const top = Math.max(1, ...numbers)

  const finding = result?.findings[0]
  const outstanding = result?.outstanding[0]
  const tone = problem !== '' ? 'idle' : finding ? (finding.priority === 'high' ? 'bad' : 'warn') : outstanding || (result?.questions.length ?? 0) > 0 ? 'warn' : 'ok'

  return (
    <div className="play">
      <div className="play__controls">
        <div className="play__presets" role="group" aria-label="Example situations">
          {PRESETS.map((preset) => (
            <button key={preset.name} type="button" className="chip" onClick={() => setInput(preset.input)}>
              {preset.name}
            </button>
          ))}
        </div>

        {FIELDS.map((f) => (
          <div className="play__field" key={f.key}>
            <label htmlFor={`play-${f.key}`}>{f.label}</label>
            <div className="stepper">
              <button type="button" onClick={() => nudge(f.key, -1)} aria-label={`One less ${f.label.toLowerCase()}`}>
                −
              </button>
              <input
                id={`play-${f.key}`}
                inputMode="decimal"
                autoComplete="off"
                value={input[f.key]}
                placeholder={f.optional ? 'none' : ''}
                onChange={(event) => set(f.key, event.target.value.trim())}
                aria-invalid={input[f.key] !== '' && !VALID.test(input[f.key])}
              />
              <button type="button" onClick={() => nudge(f.key, 1)} aria-label={`One more ${f.label.toLowerCase()}`}>
                +
              </button>
            </div>
            <span className="play__unit">lengths</span>
          </div>
        ))}
        <div className="play__field">
          <label htmlFor="play-scheduled">Next delivery promised</label>
          <input id="play-scheduled" type="date" className="play__date" value={input.scheduled} onChange={(event) => set('scheduled', event.target.value)} />
        </div>
        {problem !== '' && (
          <p className="play__problem" role="alert">
            {problem}
          </p>
        )}
      </div>

      <div className={`play__result play__result--${tone}${busy ? ' is-busy' : ''}`} aria-live="polite">
        <div className="play__bars" aria-hidden="true">
          {FIELDS.map((f, i) => (
            <div className="play__bar" key={f.key}>
              <span className="play__bar-value">{input[f.key] === '' ? '—' : input[f.key]}</span>
              <div className="play__bar-track">
                <div
                  className={`play__bar-fill${finding && f.key === 'received' ? ' is-flag' : ''}`}
                  style={{ height: `${(numbers[i] / top) * 100}%`, transitionDuration: reduced ? '0s' : '0.6s' }}
                />
              </div>
              <span className="play__bar-label">{f.label}</span>
            </div>
          ))}
        </div>

        <div className="play__verdict">
          {failure !== '' && <p className="play__failure">{failure}</p>}
          {problem === '' && failure === '' && result === null && <p>Asking the engine…</p>}
          {problem === '' && result !== null && (
            <>
              <p className="play__status">
                {finding ? 'Needs review' : outstanding ? 'Still to be delivered' : (result.questions.length > 0 ? 'A person needs to decide' : 'Nothing to review')}
              </p>
              {finding && (
                <>
                  <p className="play__summary">{finding.summary}</p>
                  {finding.difference !== null && (
                    <p className="play__figure">
                      <span>{finding.difference}</span> {finding.unit} difference
                    </p>
                  )}
                  <ul className="play__evidence">
                    {finding.evidence.map((e) => (
                      <li key={e.documentId + e.field}>
                        <strong>{e.filename}</strong>, page {e.page}: <q>{e.excerpt.replace(/\s+/g, ' ')}</q>
                      </li>
                    ))}
                  </ul>
                </>
              )}
              {!finding && outstanding && (
                <p className="play__summary">
                  {outstanding.quantity} {outstanding.unit} are still due{outstanding.scheduled ? `, promised for ${outstanding.scheduled}` : ', with no date given'}.{' '}
                  {outstanding.overdue
                    ? 'That day has passed, so it needs a person to find out whether it arrived. It is still not called a shortage.'
                    : 'That is not a shortage, and it is not flagged as one.'}
                </p>
              )}
              {!finding && !outstanding && result.questions.map((qn) => <p className="play__summary" key={qn}>{qn}</p>)}
              {!finding && !outstanding && result.questions.length === 0 && (
                <p className="play__summary">Every figure that exists agrees. A document that does not exist is shown as missing, never counted as zero.</p>
              )}
            </>
          )}
          <p className="play__note">This is the real reconciliation engine, with exact arithmetic. Nothing you type is saved.</p>
        </div>
      </div>
    </div>
  )
}
