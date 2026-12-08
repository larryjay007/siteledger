package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
)

func playgroundCall(t *testing.T, query string) (int, purchaseReconciliation) {
	t.Helper()
	h := NewRouter(Deps{})
	rec := call(h, "GET", "/api/playground/reconcile?"+query, "")
	var v purchaseReconciliation
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, v
}

func TestPlaygroundReportsTheEightLengths(t *testing.T) {
	code, v := playgroundCall(t, "ordered=100&dispatched=100&received=92&invoiced=100")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if len(v.Findings) != 1 || v.Findings[0].Kind != "quantity_mismatch" || *v.Findings[0].Difference != "8" {
		t.Fatalf("findings = %+v", v.Findings)
	}
	if v.Findings[0].Priority != "high" || len(v.Findings[0].Evidence) != 2 {
		t.Errorf("finding = %+v", v.Findings[0])
	}
}

func TestPlaygroundAgreeingFiguresHaveNoFindings(t *testing.T) {
	_, v := playgroundCall(t, "ordered=100&dispatched=100&received=100&invoiced=100")
	if len(v.Findings) != 0 || len(v.Outstanding) != 0 {
		t.Errorf("findings = %+v outstanding = %+v", v.Findings, v.Outstanding)
	}
}

func TestPlaygroundPartialDeliveryIsOutstandingNotShortage(t *testing.T) {
	_, v := playgroundCall(t, "ordered=100&dispatched=60&received=60&invoiced=60&scheduled=2026-12-18")
	if len(v.Outstanding) != 1 || v.Outstanding[0].Quantity != "40" || v.Outstanding[0].Scheduled == nil || *v.Outstanding[0].Scheduled != "2026-12-18" {
		t.Fatalf("outstanding = %+v", v.Outstanding)
	}
	for _, f := range v.Findings {
		if f.Kind == "quantity_mismatch" {
			t.Errorf("a partial delivery was reported as a mismatch: %+v", f)
		}
	}
}

func TestPlaygroundExactDecimalsAndAMissingDocumentIsNotZero(t *testing.T) {
	_, v := playgroundCall(t, "ordered=0.3&dispatched=0.3&received=0.3&invoiced=0.3")
	if len(v.Findings) != 0 {
		t.Errorf("0.3 against 0.3 gave findings: %+v", v.Findings)
	}
	// No invoice at all: that must not be treated as an invoice for 0.
	_, v = playgroundCall(t, "ordered=100&dispatched=100&received=100")
	for _, f := range v.Findings {
		if f.Kind == "quantity_mismatch" {
			t.Errorf("a missing invoice was treated as a quantity of zero: %+v", f)
		}
	}
	if v.Rows[0].Invoiced != nil {
		t.Errorf("invoiced = %v, want nil (not known)", *v.Rows[0].Invoiced)
	}
}

func TestPlaygroundRefusesBadInput(t *testing.T) {
	for _, q := range []string{
		"", "ordered=abc", "ordered=-5&received=1", "ordered=100&received=1e9", "ordered=100000000",
		"ordered=100&received=1.23456", "ordered=100&dispatched=60&scheduled=tomorrow", "ordered=1,5",
	} {
		if code, _ := playgroundCall(t, q); code != http.StatusBadRequest {
			t.Errorf("query %q: status = %d, want 400", q, code)
		}
	}
}
