import { useEffect, useRef } from 'react'
import { Link } from 'react-router-dom'
import { HeroScene } from '../components/landing/HeroScene'
import { LandingSections } from '../components/landing/Sections'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useReducedMotion } from '../lib/useReducedMotion'
import { APP_NAME } from '../lib/brand'
import '../landing.css'

/** The front door: says what the product does, in motion, and leads into the demo. */
export function LandingPage() {
  useDocumentTitle(`${APP_NAME}: every difference in the paper trail, found`)
  const hero = useRef<HTMLElement | null>(null)
  const reduced = useReducedMotion()

  // A slow glow follows the pointer. It is decoration only, so it is skipped with reduced motion.
  useEffect(() => {
    const element = hero.current
    if (!element || reduced) return
    let frame = 0
    const move = (event: PointerEvent) => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => {
        const box = element.getBoundingClientRect()
        element.style.setProperty('--px', `${((event.clientX - box.left) / box.width) * 100}%`)
        element.style.setProperty('--py', `${((event.clientY - box.top) / box.height) * 100}%`)
      })
    }
    element.addEventListener('pointermove', move)
    return () => {
      cancelAnimationFrame(frame)
      element.removeEventListener('pointermove', move)
    }
  }, [reduced])

  return (
    <>
      <section className="hero" ref={hero}>
        <div className="hero__inner">
          <div className="hero__copy">
            <p className="hero__eyebrow">Construction records, reconciled</p>
            <h1 className="hero__title">
              Four documents. One purchase. <span className="hero__accent">Every difference found.</span>
            </h1>
            <p className="hero__lede">
              {APP_NAME} reads the purchase order, dispatch note, receiving report and invoice, then shows exactly where
              the paper trail disagrees, with the page and the words as proof.
            </p>
            <div className="hero__actions">
              <Link to="/projects" className="btn-glow">
                Open the live demo
              </Link>
              <a href="#how" className="btn-ghost">
                See how it works
              </a>
            </div>
            <ul className="hero__promises" aria-label="Our promises">
              <li>Never accuses anyone</li>
              <li>Never guesses a missing figure</li>
              <li>Every number traced to its page</li>
            </ul>
          </div>
          <div className="hero__art">
            <HeroScene />
          </div>
        </div>
      </section>
      <LandingSections />
    </>
  )
}
