package httpapi

import (
	"math/big"
	"net/http"
	"regexp"
	"time"

	"siteledger/internal/reconcile"
)

// quantityText is the only shape of number the playground accepts: up to 7 digits, up to 4 decimals.
var quantityText = regexp.MustCompile(`^\d{1,7}(\.\d{1,4})?$`)

// playground lets a visitor of the front page try the real reconciliation engine: four quantities in,
// the engine's own answer out. It stores nothing and needs no database. The documents are made up on
// the spot (they are not real files), so nothing here can touch a project's data.
//
//	GET /api/playground/reconcile?ordered=100&dispatched=100&received=92&invoiced=100[&scheduled=2026-12-18]
//
// A quantity left out means "no such document", which the engine treats as missing, never as zero.
func (h *handlers) playground(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ordered, ok := parseQuantity(q.Get("ordered"), true)
	if !ok {
		writeError(w, http.StatusBadRequest, "Give the ordered quantity as a plain number, for example 100.")
		return
	}
	var docs []reconcile.Doc
	add := func(id, docType, file string, qty *big.Rat) reconcile.Doc {
		d := reconcile.Doc{ID: id, Filename: file, Type: docType, Reference: "DEMO-" + id, Verified: true}
		if qty != nil {
			d.Items = []reconcile.Item{{
				ID: id + "-row", Description: "12mm reinforcement bar", Unit: "lengths", Quantity: qty,
				Page: 1, Excerpt: "12mm reinforcement bar   " + reconcile.Q(qty) + "   lengths",
			}}
		}
		return d
	}
	docs = append(docs, add("po", reconcile.PurchaseOrder, "demo-purchase-order.pdf", ordered))
	for _, f := range []struct{ param, id, typ, file string }{
		{"dispatched", "dn", reconcile.DeliveryNote, "demo-dispatch-note.pdf"},
		{"received", "grn", reconcile.ReceivingReport, "demo-receiving-report.pdf"},
		{"invoiced", "inv", reconcile.Invoice, "demo-invoice.pdf"},
	} {
		if q.Get(f.param) == "" {
			continue // this document does not exist
		}
		qty, ok := parseQuantity(q.Get(f.param), false)
		if !ok {
			writeError(w, http.StatusBadRequest, "Give each quantity as a plain number, for example 92, or leave it empty for no document.")
			return
		}
		d := add(f.id, f.typ, f.file, qty)
		if f.id == "dn" && q.Get("scheduled") != "" {
			t, err := time.Parse("2006-01-02", q.Get("scheduled"))
			if err != nil {
				writeError(w, http.StatusBadRequest, "Give the scheduled date as YYYY-MM-DD.")
				return
			}
			d.Scheduled = t
		}
		docs = append(docs, d)
	}
	writeJSON(w, http.StatusOK, toPurchaseView(reconcile.Reconcile("demo", "Demo purchase (synthetic)", docs), h.today()))
}

func parseQuantity(s string, required bool) (*big.Rat, bool) {
	if s == "" {
		return nil, !required
	}
	if !quantityText.MatchString(s) {
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}
