// The five test scenarios from docs/MVP.md, as data. Everything here is FICTIONAL.
//
// Money is in kobo (1 naira = 100 kobo) as whole numbers, so no calculation ever rounds.
//
// `expected` says what SiteLedger should conclude. Later stages (matching, reconciliation)
// test against it, and it is written into samples/manifest.json.

export const CONTRACTOR = {
  name: 'Brightfield Construction Ltd',
  address: '14 Admiralty Way, Lekki Phase 1, Lagos',
}

export const PROJECT = 'Lekki Phase 2'

// The same material is written differently by each party. That is deliberate: it is what
// real paperwork looks like, and what the matching stage has to cope with.
export const CATALOG = {
  rebar: {
    unitPrice: 950000, // NGN 9,500.00 per length
    po: { description: '12mm reinforcement bar (Y12), 12m lengths', specification: 'BS 4449 Grade 500B', unit: 'lengths' },
    dn: { description: '12mm rebar, 12m', unit: 'lengths' },
    grn: { description: 'Y12 bars, 12m', unit: 'pcs' },
    inv: { description: '12mm reinforcement bar, 12m', unit: 'lengths' },
  },
  wire: {
    unitPrice: 2800000, // NGN 28,000.00 per roll
    po: { description: 'Binding wire, 25kg roll', specification: 'Annealed, 1.6mm', unit: 'rolls' },
    dn: { description: 'Binding wire 25kg', unit: 'rolls' },
    grn: { description: 'Binding wire (25kg rolls)', unit: 'rolls' },
    inv: { description: 'Binding wire, 25kg roll', unit: 'rolls' },
  },
}

export const scenarios = [
  {
    id: 'A',
    slug: 'A-normal',
    title: 'Normal transaction',
    story: 'Everything ordered was dispatched, received and invoiced. Supplier name written four ways.',
    refs: { po: 'PO/LKP2/0142', dn: 'DN-88213', grn: 'GRN-LKP2-031', inv: 'INV-2026-3340' },
    dates: { po: '2026-12-02', dn: '2026-12-04', grn: '2026-12-04', inv: '2026-12-05' },
    suppliers: { po: 'Okafor Steel Limited', dn: 'Okafor Steel Ltd', grn: 'Okafor Steel', inv: 'OKAFOR STEEL LIMITED' },
    lines: [
      { item: 'rebar', ordered: 100, dispatched: 100, received: 100, invoiced: 100 },
      { item: 'wire', ordered: 4, dispatched: 4, received: 4, invoiced: 4 },
    ],
    remarks: {},
    expected: {
      match: 'strong',
      discrepancies: [],
      note: 'No quantity or price difference.',
    },
  },
  {
    id: 'B',
    slug: 'B-quantity-discrepancy',
    title: 'Quantity discrepancy',
    story: 'The site counted 92 lengths at offloading, but the supplier invoiced 100.',
    refs: { po: 'PO/LKP2/0143', dn: 'DN-88290', grn: 'GRN-LKP2-032', inv: 'INV-2026-3351' },
    dates: { po: '2026-12-03', dn: '2026-12-07', grn: '2026-12-07', inv: '2026-12-08' },
    suppliers: { po: 'Okafor Steel Ltd', dn: 'Okafor Steel Ltd', grn: 'Okafor Steel Ltd', inv: 'Okafor Steel Ltd' },
    lines: [
      { item: 'rebar', ordered: 100, dispatched: 100, received: 92, invoiced: 100 },
      { item: 'wire', ordered: 4, dispatched: 4, received: 4, invoiced: 4 },
    ],
    remarks: { grn: 'Counted at offloading by the store keeper.' },
    expected: {
      match: 'strong',
      discrepancies: [
        {
          kind: 'quantity_mismatch',
          item: '12mm reinforcement bar',
          received: 92,
          invoiced: 100,
          difference: 8,
          unit: 'lengths',
        },
      ],
      note: 'Flag 8 lengths between what was received and what was invoiced. Do not call it theft or fraud.',
    },
  },
  {
    id: 'C',
    slug: 'C-partial-delivery',
    title: 'Partial delivery',
    story: '100 lengths ordered. 60 delivered now, 40 scheduled for 18 December. The invoice is for what was delivered.',
    refs: { po: 'PO/LKP2/0144', dn: 'DN-88311', grn: 'GRN-LKP2-033', inv: 'INV-2026-3366' },
    dates: { po: '2026-12-04', dn: '2026-12-08', grn: '2026-12-08', inv: '2026-12-09' },
    suppliers: { po: 'Okafor Steel Limited', dn: 'Okafor Steel Limited', grn: 'Okafor Steel Limited', inv: 'Okafor Steel Limited' },
    lines: [
      { item: 'rebar', ordered: 100, dispatched: 60, received: 60, invoiced: 60 },
      { item: 'wire', ordered: 4, dispatched: 4, received: 4, invoiced: 4 },
    ],
    remarks: { dn: 'Part delivery. Balance of 40 lengths to follow on 18 Dec 2026.' },
    expected: {
      match: 'strong',
      discrepancies: [],
      outstanding: [{ item: '12mm reinforcement bar', quantity: 40, unit: 'lengths', scheduled: '2026-12-18' }],
      note: 'Not a shortage: 40 lengths are outstanding and scheduled. Report them as outstanding.',
    },
  },
  {
    id: 'D',
    slug: 'D-missing-po-reference',
    title: 'Invoice without a purchase order reference',
    story: 'The invoice names neither the purchase order nor the delivery note. Only supplier, project, material, quantity and dates link it.',
    refs: { po: 'PO/LKP2/0145', dn: 'DN-88355', grn: 'GRN-LKP2-034', inv: 'INV-2026-3372' },
    dates: { po: '2026-12-01', dn: '2026-12-03', grn: '2026-12-03', inv: '2026-12-04' },
    suppliers: { po: 'Okafor Steel Limited', dn: 'Okafor Steel Limited', grn: 'Okafor Steel Limited', inv: 'Okafor Steel' },
    lines: [{ item: 'rebar', ordered: 100, dispatched: 100, received: 100, invoiced: 100 }],
    invoiceDescriptions: { rebar: '12mm rebar (12 metre)' },
    invoiceOmitsReferences: true,
    remarks: {},
    expected: {
      match: 'possible',
      discrepancies: [],
      note: 'Suggest the match from the other evidence, and ask a person to confirm it. Do not merge it automatically.',
    },
  },
  {
    id: 'E',
    slug: 'E-duplicate-invoice',
    title: 'Duplicate invoice',
    story: 'The same invoice arrives three times: the original, an identical copy of the file, and a re-saved copy with the same content.',
    refs: { po: 'PO/LKP2/0146', dn: 'DN-88402', grn: 'GRN-LKP2-035', inv: 'INV-2026-3380' },
    dates: { po: '2026-12-02', dn: '2026-12-04', grn: '2026-12-04', inv: '2026-12-07' },
    suppliers: { po: 'Okafor Steel Limited', dn: 'Okafor Steel Limited', grn: 'Okafor Steel Limited', inv: 'Okafor Steel Limited' },
    lines: [{ item: 'rebar', ordered: 100, dispatched: 100, received: 100, invoiced: 100 }],
    remarks: {},
    duplicateInvoices: ['05-invoice-identical-copy.pdf', '06-invoice-resaved-copy.pdf'],
    expected: {
      match: 'strong',
      discrepancies: [{ kind: 'possible_duplicate', document: 'invoice', reference: 'INV-2026-3380' }],
      note: 'Flag the copies as possible duplicates and count the invoice once. The identical copy has the same SHA-256; the re-saved copy does not, so it must be caught by its reference and content.',
    },
  },
]
