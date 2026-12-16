// Small animated drawings for the "how it works" slides. Each one runs when its slide becomes active
// (the carousel adds the class "is-active"), and is a still, finished picture without motion.

const SHEET = '#f6f4ee'

export function UploadArt() {
  return (
    <svg className="art" viewBox="0 0 320 200" aria-hidden="true">
      <rect className="art__tray" x="60" y="128" width="200" height="50" rx="10" />
      <text className="art__label" x="160" y="170" textAnchor="middle">
        drop PDFs or photos here
      </text>
      {[0, 1, 2].map((i) => (
        <g key={i} className="art__fall" style={{ ['--i' as string]: i }}>
          <rect x={86 + i * 52} y="40" width="40" height="52" rx="5" fill={SHEET} />
          <rect x={92 + i * 52} y="50" width="22" height="4" rx="2" fill="#cfd5df" />
          <rect x={92 + i * 52} y="60" width="28" height="4" rx="2" fill="#cfd5df" />
          <rect x={92 + i * 52} y="76" width="16" height="6" rx="2" fill="#1f3a5f" />
        </g>
      ))}
    </svg>
  )
}

export function ReadArt() {
  return (
    <svg className="art" viewBox="0 0 320 200" aria-hidden="true">
      <rect x="70" y="20" width="150" height="160" rx="10" fill={SHEET} />
      <rect x="86" y="40" width="90" height="6" rx="3" fill="#cfd5df" />
      <rect x="86" y="58" width="116" height="6" rx="3" fill="#cfd5df" />
      <rect className="art__mark" x="82" y="82" width="124" height="22" rx="4" />
      <text x="90" y="98" className="art__mono" fill="#1c2230">
        12mm rebar   92   lengths
      </text>
      <rect x="86" y="120" width="100" height="6" rx="3" fill="#cfd5df" />
      <rect x="86" y="138" width="70" height="6" rx="3" fill="#cfd5df" />
      <rect className="art__scan" x="70" y="20" width="150" height="3" rx="1.5" />
      <g className="art__tag">
        <rect x="196" y="62" width="104" height="44" rx="10" />
        <text x="248" y="80" textAnchor="middle" className="art__tag-title">
          page 1
        </text>
        <text x="248" y="96" textAnchor="middle" className="art__tag-sub">
          “92 lengths”
        </text>
      </g>
    </svg>
  )
}

export function ConfirmArt() {
  return (
    <svg className="art" viewBox="0 0 320 200" aria-hidden="true">
      <rect x="80" y="30" width="160" height="110" rx="12" fill={SHEET} />
      <rect x="98" y="48" width="84" height="6" rx="3" fill="#cfd5df" />
      <rect x="98" y="64" width="110" height="6" rx="3" fill="#cfd5df" />
      <rect x="98" y="80" width="64" height="6" rx="3" fill="#cfd5df" />
      <g className="art__pill-a">
        <rect x="98" y="106" width="116" height="24" rx="12" fill="#fdf0d4" stroke="#b86e00" />
        <text x="156" y="122" textAnchor="middle" className="art__pill-text" fill="#7a4f00">
          Ready for review
        </text>
      </g>
      <g className="art__pill-b">
        <rect x="98" y="106" width="116" height="24" rx="12" fill="#e4f2ea" stroke="#1d6b3f" />
        <text x="162" y="122" textAnchor="middle" className="art__pill-text" fill="#1d6b3f">
          Confirmed
        </text>
        <path className="art__check" d="M112 118 l5 5 l9 -10" pathLength={1} />
      </g>
      <text x="160" y="174" textAnchor="middle" className="art__label">
        you decide what counts
      </text>
    </svg>
  )
}

const BARS = [
  { label: 'Ordered', value: 100, x: 44 },
  { label: 'Dispatched', value: 100, x: 112 },
  { label: 'Received', value: 92, x: 180, differs: true },
  { label: 'Invoiced', value: 100, x: 248 },
]

export function ReconcileArt() {
  return (
    <svg className="art" viewBox="0 0 320 200" aria-hidden="true">
      <line x1="30" y1="150" x2="300" y2="150" stroke="rgba(255,255,255,.3)" />
      {BARS.map((bar, i) => {
        const height = bar.value * 1.1
        return (
          <g key={bar.label} className="art__bar" style={{ ['--i' as string]: i }}>
            <rect x={bar.x} y={150 - height} width="40" height={height} rx="5" fill={bar.differs ? '#f2b84b' : '#6f8fbd'} />
            <text x={bar.x + 20} y={150 - height - 6} textAnchor="middle" className="art__num" fill={bar.differs ? '#f2b84b' : '#e9eef6'}>
              {bar.value}
            </text>
            <text x={bar.x + 20} y="168" textAnchor="middle" className="art__axis">
              {bar.label}
            </text>
          </g>
        )
      })}
      <g className="art__gap">
        <text x="200" y="14" textAnchor="middle" className="art__num" fill="#f2b84b">
          8 to review
        </text>
        <path d="M200 19 V30" stroke="#f2b84b" strokeDasharray="2 2" />
      </g>
    </svg>
  )
}

const STEPS = ['Needs review', 'Investigating', 'Explained', 'Resolved']

export function ReviewArt() {
  return (
    <svg className="art" viewBox="0 0 320 200" aria-hidden="true">
      <line x1="50" y1="80" x2="270" y2="80" stroke="rgba(255,255,255,.25)" strokeWidth="3" strokeLinecap="round" />
      <line className="art__progress" x1="50" y1="80" x2="270" y2="80" pathLength={1} />
      {STEPS.map((step, i) => (
        <g key={step} className="art__step" style={{ ['--i' as string]: i }}>
          <circle cx={50 + i * 73.3} cy="80" r="11" />
          <text x={50 + i * 73.3} y="112" textAnchor="middle" className="art__axis">
            {step}
          </text>
        </g>
      ))}
      <g className="art__note">
        <rect x="52" y="136" width="216" height="36" rx="10" />
        <text x="160" y="159" textAnchor="middle" className="art__note-text">
          A difference is never an accusation
        </text>
      </g>
    </svg>
  )
}
