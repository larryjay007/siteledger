// The hero picture: the four documents of one purchase drift in, thread lines connect them to the
// comparison, and the one figure that differs (92 received against 100 invoiced) lights up.
// It is a drawing of the real scenario B from the sample set, and says so.

interface DocCard {
  key: string
  x: number
  y: number
  title: string
  qty: string
  delay: string
  differs?: boolean
}

const CARDS: DocCard[] = [
  { key: 'po', x: 24, y: 40, title: 'PURCHASE ORDER', qty: '100', delay: '0.1s' },
  { key: 'dn', x: 426, y: 40, title: 'DISPATCH NOTE', qty: '100', delay: '0.25s' },
  { key: 'grn', x: 24, y: 330, title: 'RECEIVING REPORT', qty: '92', delay: '0.4s', differs: true },
  { key: 'inv', x: 426, y: 330, title: 'INVOICE', qty: '100', delay: '0.55s' },
]

// Each thread runs from a card's inner edge to the comparison node in the middle.
const THREADS = [
  { d: 'M174 100 C 250 100, 268 170, 290 206', delay: '1.0s' },
  { d: 'M426 100 C 350 100, 332 170, 310 206', delay: '1.15s' },
  { d: 'M174 390 C 250 390, 268 270, 290 234', delay: '1.3s' },
  { d: 'M426 390 C 350 390, 332 270, 310 234', delay: '1.45s' },
]

export function HeroScene() {
  return (
    <svg
      className="scene"
      viewBox="0 0 600 470"
      role="img"
      aria-label="Four documents of one purchase, a purchase order, a dispatch note, a receiving report and an invoice, are compared. Three say 100 lengths; the receiving report says 92, so 8 lengths are flagged as needing review."
    >
      <defs>
        <radialGradient id="node-glow" cx="50%" cy="50%" r="50%">
          <stop offset="0%" stopColor="#f2b84b" stopOpacity="0.55" />
          <stop offset="100%" stopColor="#f2b84b" stopOpacity="0" />
        </radialGradient>
      </defs>

      <text className="scene__caption" x="300" y="26" textAnchor="middle">
        ONE PURCHASE · SYNTHETIC EXAMPLE
      </text>

      {THREADS.map((thread) => (
        <g key={thread.d} style={{ ['--d' as string]: thread.delay }}>
          <path className="scene__thread" d={thread.d} pathLength={1} />
          <path className="scene__flow" d={thread.d} pathLength={1} />
        </g>
      ))}

      <g className="scene__node">
        <circle className="scene__halo" cx="300" cy="220" r="70" fill="url(#node-glow)" />
        <circle className="scene__ring" cx="300" cy="220" r="40" />
        <circle className="scene__core" cx="300" cy="220" r="30" />
        <text x="300" y="217" textAnchor="middle" className="scene__node-label">
          COMPARE
        </text>
        <text x="300" y="231" textAnchor="middle" className="scene__node-sub">
          exactly
        </text>
      </g>

      {CARDS.map((card) => (
        <g key={card.key} className="doc-in" style={{ ['--d' as string]: card.delay }}>
          <g className={`doc-float${card.differs ? ' doc--differs' : ''}`} style={{ ['--f' as string]: card.delay }}>
            <rect className="doc__sheet" x={card.x} y={card.y} width="150" height="120" rx="10" />
            <rect className="doc__bar" x={card.x} y={card.y} width="150" height="26" rx="10" />
            <rect className="doc__bar-fill" x={card.x} y={card.y + 14} width="150" height="12" />
            <text className="doc__title" x={card.x + 12} y={card.y + 17}>
              {card.title}
            </text>
            <rect className="doc__line" x={card.x + 12} y={card.y + 40} width="96" height="5" rx="2.5" />
            <rect className="doc__line" x={card.x + 12} y={card.y + 54} width="70" height="5" rx="2.5" />
            <text className="doc__qty" x={card.x + 12} y={card.y + 100}>
              {card.qty}
            </text>
            <text className="doc__unit" x={card.x + 12 + (card.qty.length === 3 ? 62 : 46)} y={card.y + 100}>
              lengths
            </text>
            {card.differs && <circle className="doc__pulse" cx={card.x + 132} cy={card.y + 92} r="6" />}
          </g>
        </g>
      ))}

      <g className="scene__chip">
        <rect x="196" y="326" width="208" height="58" rx="12" />
        <text x="300" y="351" textAnchor="middle" className="scene__chip-title">
          8 lengths need review
        </text>
        <text x="300" y="370" textAnchor="middle" className="scene__chip-sub">
          received 92 · invoiced 100
        </text>
      </g>
    </svg>
  )
}
