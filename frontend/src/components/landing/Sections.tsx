import { Carousel } from './Carousel'
import { Playground } from './Playground'
import { Tour } from './Tour'
import { ConfirmArt, ReadArt, ReconcileArt, ReviewArt, UploadArt } from './Illustrations'
import { useReveal } from '../../lib/useReveal'

const HOW = [
  {
    title: 'Upload',
    content: (
      <Slide art={<UploadArt />} step="1" heading="Drop in the paperwork" >
        Purchase orders, dispatch notes, receiving reports and invoices, as PDFs, or a photo of a handwritten page.
        Originals are kept exactly as uploaded.
      </Slide>
    ),
  },
  {
    title: 'Read',
    content: (
      <Slide art={<ReadArt />} step="2" heading="Every value shows where it came from">
        The document is read for you, and each figure links to its page and the exact words. Anything wrong, you correct,
        and the original reading is kept.
      </Slide>
    ),
  },
  {
    title: 'Confirm',
    content: (
      <Slide art={<ConfirmArt />} step="3" heading="You confirm what counts">
        Only documents you have confirmed are compared. Nothing is decided behind your back.
      </Slide>
    ),
  },
  {
    title: 'Reconcile',
    content: (
      <Slide art={<ReconcileArt />} step="4" heading="Ordered, dispatched, received, invoiced">
        Exact arithmetic, never rounded and never done by the language model. 0.1 + 0.2 is exactly 0.3.
      </Slide>
    ),
  },
  {
    title: 'Review',
    content: (
      <Slide art={<ReviewArt />} step="5" heading="Work through what differs">
        Each difference gets a status and a history. “Needs review” is as far as the software goes. People decide the
        rest.
      </Slide>
    ),
  },
]

function Slide({ art, step, heading, children }: { art: React.ReactNode; step: string; heading: string; children: React.ReactNode }) {
  return (
    <article className="slide">
      <div className="slide__art">{art}</div>
      <div className="slide__text">
        <span className="slide__step">Step {step}</span>
        <h3>{heading}</h3>
        <p>{children}</p>
      </div>
    </article>
  )
}

const CASES = [
  { title: 'Everything agrees', tone: 'ok', figures: '100 · 100 · 100 · 100', body: 'Ordered, dispatched, received and invoiced all match. Nothing to review, and it says so plainly.' },
  { title: 'Received less than invoiced', tone: 'bad', figures: '100 · 100 · 92 · 100', body: '8 lengths were invoiced but not received. Flagged for review, with the receiving report and the invoice side by side.' },
  { title: 'A delivery in two parts', tone: 'warn', figures: '100 ordered · 60 + 40 later', body: 'The second delivery is scheduled, so 40 lengths are outstanding. That is not a shortage, and it is not flagged as one.' },
  { title: 'An invoice with no order number', tone: 'warn', figures: 'matched by evidence', body: 'It is placed by supplier, project, material and quantity, with the reasons shown. It is a suggestion, and you decide.' },
  { title: 'The same invoice, three times', tone: 'bad', figures: '3 copies · counted once', body: 'Identical and re-saved copies are recognised, counted once, and flagged as a possible duplicate for a person to confirm.' },
]

/** The two carousel sections of the front page. */
export function LandingSections() {
  const [howRef, howSeen] = useReveal<HTMLElement>(0.15)
  const [casesRef, casesSeen] = useReveal<HTMLElement>(0.15)
  const [playRef, playSeen] = useReveal<HTMLElement>(0.15)
  const [watchRef, watchSeen] = useReveal<HTMLElement>(0.1)
  return (
    <>
      <section id="how" className={`band reveal${howSeen ? ' is-in' : ''}`} ref={howRef}>
        <div className="band__inner">
          <p className="band__eyebrow">How it works</p>
          <h2 className="band__title">From a pile of paperwork to a clear list of differences</h2>
          <Carousel label="How SiteLedger works, in five steps" slides={HOW} />
        </div>
      </section>

      <section id="watch" className={`band reveal${watchSeen ? ' is-in' : ''}`} ref={watchRef}>
        <div className="band__inner">
          <p className="band__eyebrow">Watch it work</p>
          <h2 className="band__title">One purchase, from four documents to a decision</h2>
          <Tour />
        </div>
      </section>

      <section id="try" className={`band reveal${playSeen ? ' is-in' : ''}`} ref={playRef}>
        <div className="band__inner">
          <p className="band__eyebrow">Try it yourself</p>
          <h2 className="band__title">Change a number. Watch the engine react.</h2>
          <Playground />
        </div>
      </section>

      <section className={`band band--alt reveal${casesSeen ? ' is-in' : ''}`} ref={casesRef}>
        <div className="band__inner">
          <p className="band__eyebrow">Real cases, handled with care</p>
          <h2 className="band__title">The situations that cost contractors money</h2>
          <Carousel
            label="Cases SiteLedger handles"
            interval={6500}
            slides={CASES.map((c) => ({
              title: c.title,
              content: (
                <article className={`case case--${c.tone}`}>
                  <span className="case__figures">{c.figures}</span>
                  <h3>{c.title}</h3>
                  <p>{c.body}</p>
                  <span className="case__tag">Synthetic example</span>
                </article>
              ),
            }))}
          />
        </div>
      </section>
    </>
  )
}
