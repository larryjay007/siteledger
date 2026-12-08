// Generates the synthetic procurement documents in samples/pdfs and samples/manifest.json.
//
//   cd samples && npm install && npm run generate
//
// Every document says on the page that it is synthetic. All companies, people, vehicle
// numbers and amounts are made up.

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import PDFDocument from 'pdfkit'
import { CATALOG, CONTRACTOR, PROJECT, scenarios } from './scenarios.mjs'

const here = path.dirname(fileURLToPath(import.meta.url))
const OUT = path.join(here, 'pdfs')
const M = 40 // page margin
const W = 515 // usable width on A4
const SUPPLIER_ADDRESS = 'Plot 7, Ikorodu Industrial Estate, Lagos'
const SUPPLIER_TOWN = 'Ikorodu, Lagos' // short form for the narrow details column
const SITE = 'Lekki Phase 2 site store, Lagos'
const FOOTER = 'SYNTHETIC DEMO DOCUMENT. Fictional companies and data, made for testing SiteLedger. Not a real transaction.'

// ---- formatting (money is whole kobo, so nothing here rounds) -------------------------

function naira(kobo) {
  const whole = Math.floor(kobo / 100).toString().replace(/\B(?=(\d{3})+(?!\d))/g, ',')
  return `${whole}.${String(kobo % 100).padStart(2, '0')}`
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
function prettyDate(iso) {
  const [y, m, d] = iso.split('-')
  return `${d} ${MONTHS[Number(m) - 1]} ${y}`
}

/** VAT at 7.5%, in whole kobo, rounded half up. */
const vat = (subtotal) => Math.floor((subtotal * 75 + 500) / 1000)

// ---- drawing helpers ------------------------------------------------------------------

function newDocument(title, createdOn) {
  const created = new Date(`${createdOn}T09:00:00Z`)
  return new PDFDocument({
    size: 'A4',
    margin: M,
    info: { Title: title, Author: 'SiteLedger synthetic samples', Subject: 'SYNTHETIC DEMO DOCUMENT', CreationDate: created, ModDate: created },
  })
}

function header(doc, title, orgName, orgAddress) {
  doc.fillColor('#000').font('Helvetica-Bold').fontSize(14).text(orgName, M, 40, { lineBreak: false })
  doc.font('Helvetica').fontSize(8.5).fillColor('#444').text(orgAddress, M, 58, { lineBreak: false })
  doc.fillColor('#000').font('Helvetica-Bold').fontSize(18).text(title, M, 40, { width: W, align: 'right', lineBreak: false })
  doc.moveTo(M, 86).lineTo(M + W, 86).lineWidth(1).stroke()
}

/** Two columns of label and value pairs. Returns the y position below them. */
function details(doc, y, left, right) {
  const rows = Math.max(left.length, right.length)
  for (let i = 0; i < rows; i++) {
    const row = y + i * 16
    if (left[i]) {
      doc.font('Helvetica').fontSize(8.5).fillColor('#555').text(left[i][0], M, row, { width: 105, lineBreak: false })
      doc.font('Helvetica-Bold').fontSize(9).fillColor('#000').text(left[i][1], M + 108, row, { width: 170, lineBreak: false })
    }
    if (right[i]) {
      doc.font('Helvetica').fontSize(8.5).fillColor('#555').text(right[i][0], M + 290, row, { width: 80, lineBreak: false })
      doc.font('Helvetica-Bold').fontSize(9).fillColor('#000').text(right[i][1], M + 372, row, { width: 143, lineBreak: false })
    }
  }
  return y + rows * 16 + 14
}

/** A table with a header row. Strings must be short enough for their column. */
function table(doc, y, columns, rows) {
  let x = M
  doc.font('Helvetica-Bold').fontSize(8.5).fillColor('#000')
  for (const c of columns) {
    doc.text(c.title, x, y, { width: c.width - 4, align: c.align ?? 'left', lineBreak: false })
    x += c.width
  }
  y += 15
  doc.moveTo(M, y).lineTo(M + W, y).lineWidth(0.6).stroke()
  y += 7
  doc.font('Helvetica').fontSize(8.5)
  for (const row of rows) {
    x = M
    columns.forEach((c, i) => {
      doc.text(String(row[i] ?? ''), x, y, { width: c.width - 4, align: c.align ?? 'left', lineBreak: false })
      x += c.width
    })
    y += 19
  }
  doc.moveTo(M, y).lineTo(M + W, y).lineWidth(0.6).stroke()
  return y + 10
}

function remarks(doc, y, text) {
  doc.font('Helvetica-Bold').fontSize(8.5).fillColor('#555').text('Remarks', M, y, { lineBreak: false })
  doc.font('Helvetica').fontSize(9).fillColor('#000').text(text || 'None.', M + 108, y, { width: W - 108, lineBreak: false })
  return y + 24
}

function signatures(doc, left, right) {
  const y = 690
  doc.font('Helvetica').fontSize(8.5).fillColor('#555')
  doc.moveTo(M, y).lineTo(M + 200, y).lineWidth(0.5).stroke()
  doc.moveTo(M + 290, y).lineTo(M + 490, y).stroke()
  doc.text(left, M, y + 4, { width: 220, lineBreak: false })
  doc.text(right, M + 290, y + 4, { width: 220, lineBreak: false })
}

function footer(doc) {
  // Drawn below the bottom margin, so the margin is lowered first or the text would start a new page.
  doc.page.margins.bottom = 0
  doc.font('Helvetica-Bold').fontSize(8).fillColor('#a00').text(FOOTER, M, 805, { width: W, align: 'center', lineBreak: false })
}

// ---- the four document types ----------------------------------------------------------

function itemText(item, kind, scenario) {
  const base = CATALOG[item][kind]
  const override = kind === 'inv' ? scenario.invoiceDescriptions?.[item] : undefined
  return { ...base, description: override ?? base.description }
}

function purchaseOrder(doc, s) {
  header(doc, 'PURCHASE ORDER', CONTRACTOR.name, CONTRACTOR.address)
  let y = details(
    doc,
    104,
    [['Purchase order no.', s.refs.po], ['Order date', prettyDate(s.dates.po)], ['Project', PROJECT], ['Delivery to', SITE]],
    [['Supplier', s.suppliers.po], ['Address', SUPPLIER_TOWN], ['Required by', prettyDate(s.dates.dn)], ['Payment terms', '30 days from invoice']],
  )
  let total = 0
  const rows = s.lines.map((l, i) => {
    const it = itemText(l.item, 'po', s)
    const amount = l.ordered * CATALOG[l.item].unitPrice
    total += amount
    return [i + 1, it.description, it.specification, l.ordered, it.unit, naira(CATALOG[l.item].unitPrice), naira(amount)]
  })
  y = table(doc, y, [
    { title: 'No', width: 24 }, { title: 'Description', width: 200 }, { title: 'Specification', width: 95 },
    { title: 'Qty', width: 36, align: 'right' }, { title: 'Unit', width: 50 },
    { title: 'Unit price', width: 55, align: 'right' }, { title: 'Amount', width: 55, align: 'right' },
  ], rows)
  doc.font('Helvetica-Bold').fontSize(9).text(`All amounts in NGN. Order total, excluding VAT: NGN ${naira(total)}`, M, y, { width: W, align: 'right', lineBreak: false })
  remarks(doc, y + 30, s.remarks.po)
  signatures(doc, 'Prepared by: A. Bello, Procurement Officer', 'Approved by: T. Eze, Project Manager')
}

function dispatchNote(doc, s) {
  header(doc, 'DELIVERY NOTE', s.suppliers.dn, SUPPLIER_ADDRESS)
  let y = details(
    doc,
    104,
    [['Delivery note no.', s.refs.dn], ['Dispatch date', prettyDate(s.dates.dn)], ['Order reference', s.refs.po], ['Project', PROJECT]],
    [['Customer', CONTRACTOR.name], ['Deliver to', SITE], ['Vehicle', 'LSR-482-XY'], ['Driver', 'M. Adamu']],
  )
  const rows = s.lines.filter((l) => l.dispatched > 0).map((l, i) => {
    const it = itemText(l.item, 'dn', s)
    return [i + 1, it.description, l.dispatched, it.unit, '']
  })
  y = table(doc, y, [
    { title: 'No', width: 24 }, { title: 'Description', width: 250 }, { title: 'Qty dispatched', width: 85, align: 'right' },
    { title: 'Unit', width: 70 }, { title: 'Remarks', width: 86 },
  ], rows)
  remarks(doc, y, s.remarks.dn)
  signatures(doc, 'Dispatched by: S. Nwosu, Supplier', 'Driver signature')
}

function receivingReport(doc, s) {
  header(doc, 'SITE RECEIVING REPORT', CONTRACTOR.name, CONTRACTOR.address)
  let y = details(
    doc,
    104,
    [['Report no.', s.refs.grn], ['Date received', prettyDate(s.dates.grn)], ['Project', PROJECT], ['Supplier', s.suppliers.grn]],
    [['Delivery note no.', s.refs.dn], ['Order reference', s.refs.po], ['Location', SITE], ['Received by', 'K. Ojo, Store Keeper']],
  )
  const rows = s.lines.filter((l) => l.received > 0).map((l, i) => {
    const it = itemText(l.item, 'grn', s)
    return [i + 1, it.description, l.received, it.unit, 'Counted']
  })
  y = table(doc, y, [
    { title: 'No', width: 24 }, { title: 'Description', width: 235 }, { title: 'Qty received', width: 80, align: 'right' },
    { title: 'Unit', width: 60 }, { title: 'Checked', width: 116 },
  ], rows)
  remarks(doc, y, s.remarks.grn)
  signatures(doc, 'Received by: K. Ojo, Store Keeper', 'Site engineer')
}

function invoice(doc, s) {
  header(doc, 'INVOICE', s.suppliers.inv, SUPPLIER_ADDRESS)
  const left = [['Invoice no.', s.refs.inv], ['Invoice date', prettyDate(s.dates.inv)], ['Project', PROJECT]]
  // Scenario D: the supplier gives neither the order nor the delivery note reference.
  if (!s.invoiceOmitsReferences) {
    left.push(['Your order no.', s.refs.po], ['Delivery note no.', s.refs.dn])
  }
  let y = details(doc, 104, left, [['Bill to', CONTRACTOR.name], ['Address', 'Lekki, Lagos'], ['Payment terms', '30 days']])
  let subtotal = 0
  const rows = s.lines.filter((l) => l.invoiced > 0).map((l, i) => {
    const it = itemText(l.item, 'inv', s)
    const amount = l.invoiced * CATALOG[l.item].unitPrice
    subtotal += amount
    return [i + 1, it.description, l.invoiced, it.unit, naira(CATALOG[l.item].unitPrice), naira(amount)]
  })
  y = table(doc, y, [
    { title: 'No', width: 24 }, { title: 'Description', width: 215 }, { title: 'Qty', width: 40, align: 'right' },
    { title: 'Unit', width: 56 }, { title: 'Unit price (NGN)', width: 90, align: 'right' }, { title: 'Amount (NGN)', width: 90, align: 'right' },
  ], rows)
  const tax = vat(subtotal)
  doc.font('Helvetica').fontSize(9).fillColor('#000')
  doc.text(`Subtotal: NGN ${naira(subtotal)}`, M, y, { width: W, align: 'right', lineBreak: false })
  doc.text(`VAT (7.5%): NGN ${naira(tax)}`, M, y + 15, { width: W, align: 'right', lineBreak: false })
  doc.font('Helvetica-Bold').text(`Total due: NGN ${naira(subtotal + tax)}`, M, y + 32, { width: W, align: 'right', lineBreak: false })
  remarks(doc, y + 60, s.remarks.inv)
  signatures(doc, 'Authorised by: Accounts, Supplier', '')
}

// ---- writing files and the manifest ---------------------------------------------------

function render(file, title, createdOn, draw, scenario) {
  return new Promise((resolve, reject) => {
    const doc = newDocument(title, createdOn)
    const stream = fs.createWriteStream(file)
    stream.on('finish', resolve).on('error', reject)
    doc.pipe(stream)
    draw(doc, scenario)
    footer(doc)
    doc.end()
  })
}

function manifestDocument(file, type, scenario, kindKey) {
  const quantityKey = { purchase_order: 'ordered', dispatch_note: 'dispatched', receiving_report: 'received', invoice: 'invoiced' }[type]
  const refKey = { purchase_order: 'po', dispatch_note: 'dn', receiving_report: 'grn', invoice: 'inv' }[type]
  return {
    file,
    type,
    reference: scenario.refs[refKey],
    date: scenario.dates[refKey],
    supplier: scenario.suppliers[refKey],
    project: PROJECT,
    // Only the references the document really prints. The invoice in scenario D prints none.
    mentions: {
      purchase_order: type === 'purchase_order' ? undefined : type === 'invoice' && scenario.invoiceOmitsReferences ? undefined : scenario.refs.po,
      delivery_note: type === 'receiving_report' || (type === 'invoice' && !scenario.invoiceOmitsReferences) ? scenario.refs.dn : undefined,
    },
    lines: scenario.lines
      .filter((l) => l[quantityKey] > 0)
      .map((l) => ({ item: l.item, description: itemText(l.item, kindKey, scenario).description, quantity: l[quantityKey], unit: itemText(l.item, kindKey, scenario).unit })),
  }
}

async function main() {
  // Empty the folder rather than delete it: on Windows a folder that is open in a terminal or
  // an editor cannot be removed, but its contents can.
  fs.mkdirSync(OUT, { recursive: true })
  for (const entry of fs.readdirSync(OUT)) fs.rmSync(path.join(OUT, entry), { recursive: true, force: true })
  const manifest = { synthetic: true, note: 'All data is fictional. Generated by samples/generate.mjs.', scenarios: [] }

  for (const s of scenarios) {
    const dir = path.join(OUT, s.slug)
    fs.mkdirSync(dir, { recursive: true })
    const plan = [
      ['01-purchase-order.pdf', 'purchase_order', 'po', purchaseOrder, s.dates.po],
      ['02-delivery-note.pdf', 'dispatch_note', 'dn', dispatchNote, s.dates.dn],
      ['03-site-receiving-report.pdf', 'receiving_report', 'grn', receivingReport, s.dates.grn],
      ['04-invoice.pdf', 'invoice', 'inv', invoice, s.dates.inv],
    ]
    const documents = []
    for (const [file, type, kind, draw, date] of plan) {
      await render(path.join(dir, file), `${type} ${s.refs[{ purchase_order: 'po', dispatch_note: 'dn', receiving_report: 'grn', invoice: 'inv' }[type]]}`, date, draw, s)
      documents.push(manifestDocument(file, type, s, kind))
    }

    // Scenario E: the same invoice twice more.
    const extras = []
    if (s.duplicateInvoices) {
      const [identical, resaved] = s.duplicateInvoices
      fs.copyFileSync(path.join(dir, '04-invoice.pdf'), path.join(dir, identical))
      extras.push({ file: identical, same_as: '04-invoice.pdf', how: 'identical file: same bytes, same SHA-256' })
      // Same page content, saved again later: different metadata, so different bytes.
      await render(path.join(dir, resaved), `invoice ${s.refs.inv} (re-saved)`, '2026-12-08', invoice, s)
      extras.push({ file: resaved, same_as: '04-invoice.pdf', how: 're-saved: same content and reference, different bytes' })
    }

    manifest.scenarios.push({ id: s.id, folder: s.slug, title: s.title, story: s.story, documents, duplicates: extras, expected: s.expected })
  }

  fs.writeFileSync(path.join(here, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
  const count = manifest.scenarios.reduce((n, s) => n + s.documents.length + s.duplicates.length, 0)
  console.log(`Wrote ${count} PDFs in ${manifest.scenarios.length} scenarios, and manifest.json`)
}

main().catch((error) => {
  console.error(error)
  process.exit(1)
})
