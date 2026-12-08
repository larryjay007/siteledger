import { useCountUp } from '../lib/useCountUp'

function Count({ to }: { to: number }) {
  return <>{useCountUp(to)}</>
}

/**
 * Shows text such as "22 of 22" with each number counting up. The final text is always exactly the
 * given text, and screen readers get it at once.
 */
export function AnimatedNumber({ text }: { text: string }) {
  const parts = text.split(/(\d+)/)
  return (
    <>
      <span className="visually-hidden">{text}</span>
      <span aria-hidden="true">
        {parts.map((part, i) => (/^\d+$/.test(part) ? <Count key={i} to={Number(part)} /> : part))}
      </span>
    </>
  )
}
