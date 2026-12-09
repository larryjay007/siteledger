package agent

import (
	"context"
	"time"
)

// memSource is a Source held in memory: the synthetic scenario B of the demo project, so the tests
// exercise the agent on the same paper trail the live demo has. It counts every call, so a test can see
// what a run asked of it.
type memSource struct {
	finding  FindingInfo
	purchase PurchaseInfo
	docs     map[string]DocumentInfo
	pages    []PageText
	history  HistoryInfo
	calls    map[string]int
}

func (m *memSource) count(name string) {
	if m.calls == nil {
		m.calls = map[string]int{}
	}
	m.calls[name]++
}

func (m *memSource) Finding(context.Context) (FindingInfo, error) {
	m.count("finding")
	return m.finding, nil
}

func (m *memSource) Purchase(context.Context) (PurchaseInfo, error) {
	m.count("purchase")
	return m.purchase, nil
}

func (m *memSource) Document(_ context.Context, id string) (DocumentInfo, error) {
	m.count("document")
	d, ok := m.docs[id]
	if !ok {
		return DocumentInfo{}, ErrOutOfScope
	}
	return d, nil
}

func (m *memSource) Page(_ context.Context, id string, page int) (PageText, error) {
	m.count("page")
	if _, ok := m.docs[id]; !ok {
		return PageText{}, ErrOutOfScope
	}
	for _, p := range m.pages {
		if p.DocumentID == id && p.Page == page {
			return p, nil
		}
	}
	return PageText{}, ErrNoPage
}

func (m *memSource) Pages(context.Context) ([]PageText, error) {
	m.count("pages")
	return m.pages, nil
}

func (m *memSource) History(context.Context) (HistoryInfo, error) {
	m.count("history")
	return m.history, nil
}

// Page text as the real PDFs give it: layout spacing, and values in the middle of rows.
const (
	poText = `PURCHASE ORDER  (SYNTHETIC)
Order no.              PO/LKP2/0143
Supplier               Okafor Steel Ltd
Project                Lekki Phase 2
Order date             05 Dec 2026
1   12mm reinforcement bar (Y12), 12m lengths   BS 4449 Grade 500B     100   lengths    9,500.00     950,000.00
2   Binding wire, 25kg roll                     Annealed, 1.6mm           4   rolls     28,000.00     112,000.00
Order total, excluding VAT: NGN     1,062,000.00`

	dnText = `DELIVERY NOTE  (SYNTHETIC)
Delivery note no.     DN-88290
Order reference       PO/LKP2/0143
Supplier              Okafor Steel Ltd
1   12mm rebar, 12m                   100   lengths
2   Binding wire 25kg                   4   rolls`

	grnText = `SITE RECEIVING REPORT  (SYNTHETIC)
Report no.         GRN-LKP2-032
Order reference       PO/LKP2/0143
Delivery note no.     DN-88290
Date received      07 Dec 2026
1   Y12 bars, 12m                                                                        92   lengths
2   Binding wire (25kg rolls)                                                             4   rolls
Remarks            Counted at offloading           by  the  store  keeper.`

	invText = `INVOICE  (SYNTHETIC)
Invoice no.           INV-2026-3351
Order reference       PO/LKP2/0143
Supplier              Okafor Steel Ltd
1   12mm reinforcement bar, 12m       100   lengths    9,500.00     950,000.00
2   Binding wire, 25kg roll             4   rolls     28,000.00     112,000.00`
)

func str(s string) *string { return &s }

// scenarioB is the 100 ordered, 100 dispatched, 92 received, 100 invoiced paper trail.
func scenarioB() *memSource {
	refs := map[string]DocRef{
		"doc-po":  {ID: "doc-po", Filename: "01-purchase-order.pdf", Type: "purchase_order", Reference: "PO/LKP2/0143", Status: "verified"},
		"doc-dn":  {ID: "doc-dn", Filename: "02-delivery-note.pdf", Type: "delivery_note", Reference: "DN-88290", Status: "verified"},
		"doc-grn": {ID: "doc-grn", Filename: "03-site-receiving-report.pdf", Type: "receiving_report", Reference: "GRN-LKP2-032", Status: "verified"},
		"doc-inv": {ID: "doc-inv", Filename: "04-invoice.pdf", Type: "invoice", Reference: "INV-2026-3351", Status: "verified"},
	}
	texts := map[string]string{"doc-po": poText, "doc-dn": dnText, "doc-grn": grnText, "doc-inv": invText}
	m := &memSource{docs: map[string]DocumentInfo{}}
	for _, id := range []string{"doc-po", "doc-dn", "doc-grn", "doc-inv"} {
		r := refs[id]
		m.pages = append(m.pages, PageText{DocumentID: id, Filename: r.Filename, DocType: r.Type, Reference: r.Reference, Page: 1, Text: texts[id]})
		m.purchase.Documents = append(m.purchase.Documents, r)
	}
	m.docs["doc-po"] = DocumentInfo{DocRef: refs["doc-po"],
		Fields: []FieldInfo{{Name: "reference", Value: "PO/LKP2/0143", Page: 1, Excerpt: "Order no.              PO/LKP2/0143"}},
		Rows: []RowInfo{{Line: 1, Description: "12mm reinforcement bar (Y12), 12m lengths", Specification: "BS 4449 Grade 500B", Unit: "lengths", Quantity: "100.0000",
			UnitPrice: "9500.0000", Total: "950000.0000", Page: 1, Excerpt: "1   12mm reinforcement bar (Y12), 12m lengths   BS 4449 Grade 500B     100   lengths    9,500.00     950,000.00"}}}
	m.docs["doc-dn"] = DocumentInfo{DocRef: refs["doc-dn"],
		Fields: []FieldInfo{{Name: "reference", Value: "DN-88290", Page: 1, Excerpt: "Delivery note no.     DN-88290"}},
		Rows:   []RowInfo{{Line: 1, Description: "12mm rebar, 12m", Unit: "lengths", Quantity: "100.0000", Page: 1, Excerpt: "1   12mm rebar, 12m                   100   lengths"}}}
	m.docs["doc-grn"] = DocumentInfo{DocRef: refs["doc-grn"],
		Fields: []FieldInfo{
			{Name: "reference", Value: "GRN-LKP2-032", Page: 1, Excerpt: "Report no.         GRN-LKP2-032"},
			{Name: "remarks", Value: "Counted at offloading by the store keeper.", Page: 1, Excerpt: "Remarks            Counted at offloading           by  the  store  keeper."},
		},
		Rows: []RowInfo{{Line: 1, Description: "Y12 bars, 12m", Unit: "lengths", Quantity: "92.0000", Page: 1, Excerpt: "1   Y12 bars, 12m                                                                        92   lengths"}}}
	m.docs["doc-inv"] = DocumentInfo{DocRef: refs["doc-inv"],
		Fields: []FieldInfo{{Name: "reference", Value: "INV-2026-3351", Page: 1, Excerpt: "Invoice no.           INV-2026-3351"}},
		Rows: []RowInfo{{Line: 1, Description: "12mm reinforcement bar, 12m", Unit: "lengths", Quantity: "100.0000", UnitPrice: "9500.0000", Total: "950000.0000", Page: 1,
			Excerpt: "1   12mm reinforcement bar, 12m       100   lengths    9,500.00     950,000.00"}}}

	m.finding = FindingInfo{
		ID: "disc-1", Kind: "quantity_mismatch", Priority: "high", Status: "needs_review", PurchaseLabel: "PO/LKP2/0143",
		Summary:  "100 lengths of 12mm reinforcement bar (Y12), 12m lengths were invoiced but 92 were recorded as received: a difference of 8 lengths. Needs review.",
		Material: "12mm reinforcement bar (Y12), 12m lengths", Unit: "lengths", Expected: "92", Actual: "100", Difference: "8",
		Evidence: []EvidenceRef{
			{DocumentID: "doc-grn", Filename: "03-site-receiving-report.pdf", DocType: "receiving_report", Page: 1, Field: "quantity", Value: "92",
				Excerpt: "1   Y12 bars, 12m                                                                        92   lengths"},
			{DocumentID: "doc-inv", Filename: "04-invoice.pdf", DocType: "invoice", Page: 1, Field: "quantity", Value: "100",
				Excerpt: "1   12mm reinforcement bar, 12m       100   lengths    9,500.00     950,000.00"},
		},
		AtStake: &AtStakeInfo{Amount: "76000", UnitPrice: "9500", DocumentID: "doc-inv", Filename: "04-invoice.pdf", Page: 1},
	}
	m.purchase.Label = "PO/LKP2/0143"
	m.purchase.Complete = true
	m.purchase.Rows = []RowTotals{{Material: "12mm reinforcement bar (Y12), 12m lengths", Unit: "lengths",
		Ordered: str("100"), Dispatched: str("100"), Received: str("92"), Invoiced: str("100")}}
	m.history = HistoryInfo{}
	return m
}

var testNow = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
