import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { useReducedMotion } from '../../lib/useReducedMotion'
import { useReveal } from '../../lib/useReveal'

interface Props {
  /** Names the carousel for screen readers. */
  label: string
  slides: { title: string; content: ReactNode }[]
  /** Milliseconds between automatic slides. */
  interval?: number
}

/**
 * A swipeable carousel built on native scroll snapping, so touch, trackpad and keyboard scrolling just work.
 * It advances by itself while it is on screen, and stops when the pointer or keyboard focus is inside it, when
 * the person presses Pause, or when their system asks for reduced motion.
 */
export function Carousel({ label, slides, interval = 7000 }: Props) {
  const track = useRef<HTMLUListElement | null>(null)
  const [section, visible] = useReveal<HTMLDivElement>(0.35)
  const reduced = useReducedMotion()
  const [index, setIndex] = useState(0)
  const [playing, setPlaying] = useState(true)
  const [hold, setHold] = useState(false) // pointer or focus is inside

  const goTo = useCallback(
    (target: number) => {
      const element = track.current
      if (!element) return
      const next = (target + slides.length) % slides.length
      const slide = element.children[next] as HTMLElement | undefined
      if (!slide) return
      element.scrollTo({ left: slide.offsetLeft - element.offsetLeft, behavior: reduced ? 'auto' : 'smooth' })
      setIndex(next)
    },
    [reduced, slides.length],
  )

  // Keep the dots in step when the person swipes or scrolls by hand.
  useEffect(() => {
    const element = track.current
    if (!element) return
    let frame = 0
    const onScroll = () => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => {
        const here = element.scrollLeft + element.offsetLeft
        let best = 0
        let distance = Infinity
        Array.from(element.children).forEach((child, i) => {
          const d = Math.abs((child as HTMLElement).offsetLeft - here)
          if (d < distance) {
            distance = d
            best = i
          }
        })
        setIndex(best)
      })
    }
    element.addEventListener('scroll', onScroll, { passive: true })
    return () => {
      cancelAnimationFrame(frame)
      element.removeEventListener('scroll', onScroll)
    }
  }, [])

  const autoplay = playing && visible && !hold && !reduced
  useEffect(() => {
    if (!autoplay) return
    const timer = setTimeout(() => goTo(index + 1), interval)
    return () => clearTimeout(timer)
  }, [autoplay, goTo, index, interval])

  return (
    <div
      className="carousel"
      ref={section}
      role="region"
      aria-roledescription="carousel"
      aria-label={label}
      onPointerEnter={() => setHold(true)}
      onPointerLeave={() => setHold(false)}
      onFocus={() => setHold(true)}
      onBlur={() => setHold(false)}
      onKeyDown={(event) => {
        if (event.key === 'ArrowRight') goTo(index + 1)
        if (event.key === 'ArrowLeft') goTo(index - 1)
      }}
    >
      <ul className="carousel__track" ref={track} aria-live={autoplay ? 'off' : 'polite'} tabIndex={0}>
        {slides.map((slide, i) => (
          <li
            key={slide.title}
            className={`carousel__slide${i === index ? ' is-active' : ''}`}
            role="group"
            aria-roledescription="slide"
            aria-label={`${i + 1} of ${slides.length}: ${slide.title}`}
          >
            {slide.content}
          </li>
        ))}
      </ul>

      <div className="carousel__controls">
        <button type="button" className="carousel__btn" onClick={() => goTo(index - 1)} aria-label="Previous slide">
          <span aria-hidden="true">←</span>
        </button>
        <div className="carousel__dots">
          {slides.map((slide, i) => (
            <button
              key={slide.title}
              type="button"
              className={`carousel__dot${i === index ? ' is-active' : ''}`}
              aria-label={`Go to slide ${i + 1}: ${slide.title}`}
              aria-current={i === index ? 'true' : undefined}
              onClick={() => goTo(i)}
            />
          ))}
        </div>
        <button type="button" className="carousel__btn" onClick={() => goTo(index + 1)} aria-label="Next slide">
          <span aria-hidden="true">→</span>
        </button>
        {!reduced && (
          <button type="button" className="carousel__btn carousel__btn--text" onClick={() => setPlaying((p) => !p)}>
            {playing ? 'Pause' : 'Play'}
          </button>
        )}
      </div>
    </div>
  )
}
