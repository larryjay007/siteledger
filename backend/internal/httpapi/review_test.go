package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"siteledger/internal/store"
)

func (f *fakeDocuments) SetField(_ context.Context, _, _, name, value, normalized string) error {
	f.calls = append(f.calls, "set:"+name)
	f.lastValue, f.lastNorm = value, normalized
	return f.reviewErr
}

func (f *fakeDocuments) ClearField(_ context.Context, _, _, name string) error {
	f.calls = append(f.calls, "clear:"+name)
	return f.reviewErr
}

func (f *fakeDocuments) UpdateLineItem(_ context.Context, _, _, itemID string, e store.LineItemEdit) error {
	f.calls = append(f.calls, "update:"+itemID)
	f.lastEdit = e
	return f.reviewErr
}

func (f *fakeDocuments) AddLineItem(_ context.Context, _, _ string, e store.LineItemEdit) error {
	f.calls = append(f.calls, "add")
	f.lastEdit = e
	return f.reviewErr
}

func (f *fakeDocuments) DeleteLineItem(_ context.Context, _, _, itemID string) error {
	f.calls = append(f.calls, "delete:"+itemID)
	return f.reviewErr
}

func (f *fakeDocuments) SetDocumentType(_ context.Context, _, _, docType string) error {
	f.calls = append(f.calls, "type:"+docType)
	return f.reviewErr
}

func (f *fakeDocuments) VerifyDocument(_ context.Context, _, id string) (store.Document, error) {
	f.calls = append(f.calls, "verify")
	if f.reviewErr != nil {
		return store.Document{}, f.reviewErr
	}
	return store.Document{ID: id, Status: "verified"}, nil
}

const docPath = "/api/projects/" + testProject + "/documents/22222222-2222-2222-2222-222222222222"

// reviewEnv is an environment with one uploaded document to review.
func reviewEnv(t *testing.T) *uploadEnv {
	t.Helper()
	env := newUploadEnv(t)
	if rec := upload(env, "x.pdf", samplePDF(10)); rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d", rec.Code)
	}
	env.docs.calls = nil
	return env
}

func TestSetFieldTrimsAndNormalises(t *testing.T) {
	env := reviewEnv(t)
	rec := serve(env.router, http.MethodPut, docPath+"/fields/document_date", `{"value":"  7 Dec 2026 "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if env.docs.lastValue != "7 Dec 2026" || env.docs.lastNorm != "2026-12-07" {
		t.Errorf("store got value %q normalized %q", env.docs.lastValue, env.docs.lastNorm)
	}
	if !strings.Contains(rec.Body.String(), `"fields":[`) {
		t.Errorf("the response should show the document's values as they now stand: %s", rec.Body.String())
	}

	serve(env.router, http.MethodPut, docPath+"/fields/total_amount", `{"value":"NGN 950,000.00"}`)
	if env.docs.lastNorm != "950000.0000" {
		t.Errorf("amount normalised to %q", env.docs.lastNorm)
	}
}

func TestSetFieldRefusesBadInput(t *testing.T) {
	env := reviewEnv(t)
	cases := map[string]struct {
		path, body string
		want       int
	}{
		"a date that is not a date": {"/fields/document_date", `{"value":"next Tuesday"}`, 400},
		"an amount that is not":     {"/fields/total_amount", `{"value":"lots"}`, 400},
		"an unknown field":          {"/fields/favourite_colour", `{"value":"blue"}`, 404},
		"an extra property":         {"/fields/reference", `{"value":"x","admin":true}`, 400},
		"not json":                  {"/fields/reference", `value=x`, 400},
		"two json values":           {"/fields/reference", `{"value":"a"}{"value":"b"}`, 400},
		"a value that is too long":  {"/fields/remarks", `{"value":"` + strings.Repeat("x", 2001) + `"}`, 400},
	}
	for label, c := range cases {
		rec := serve(env.router, http.MethodPut, docPath+c.path, c.body)
		if rec.Code != c.want {
			t.Errorf("%s: status = %d, want %d (%s)", label, rec.Code, c.want, rec.Body.String())
		}
	}
	if len(env.docs.calls) != 0 {
		t.Errorf("the store must not be touched by bad input: %v", env.docs.calls)
	}
}

func TestAnEmptyValueRemovesTheField(t *testing.T) {
	env := reviewEnv(t)
	rec := serve(env.router, http.MethodPut, docPath+"/fields/remarks", `{"value":"   "}`)
	if rec.Code != http.StatusOK || len(env.docs.calls) != 1 || env.docs.calls[0] != "clear:remarks" {
		t.Errorf("status %d, calls %v", rec.Code, env.docs.calls)
	}
}

func TestLineItemEditsAreValidated(t *testing.T) {
	env := reviewEnv(t)
	good := `{"description":" Y12 bars ","specification":"","unit":"pcs","quantity":"92","unitPrice":"9,500.00","total":"874,000.00"}`
	rec := serve(env.router, http.MethodPut, docPath+"/line-items/33333333-3333-3333-3333-333333333333", good)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	e := env.docs.lastEdit
	if e.Description != "Y12 bars" || e.Quantity != "92.0000" || e.UnitPrice != "9500.0000" || e.Total != "874000.0000" || e.RawQuantity != "92" || e.RawUnitPrice != "9,500.00" {
		t.Errorf("store got %+v", e)
	}

	bad := map[string]string{
		"no description":     `{"description":"  ","quantity":"1"}`,
		"a quantity of text": `{"description":"x","quantity":"ninety two"}`,
		"a negative price":   `{"description":"x","unitPrice":"-5"}`,
		"an ambiguous total": `{"description":"x","total":"1,5"}`,
		"long description":   `{"description":"` + strings.Repeat("d", 501) + `"}`,
	}
	before := len(env.docs.calls)
	for label, body := range bad {
		if rec := serve(env.router, http.MethodPost, docPath+"/line-items", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", label, rec.Code)
		}
	}
	if len(env.docs.calls) != before {
		t.Errorf("bad rows reached the store: %v", env.docs.calls[before:])
	}
	// A missing number is allowed: the document may not show it.
	if rec := serve(env.router, http.MethodPost, docPath+"/line-items", `{"description":"Cement 50kg"}`); rec.Code != http.StatusOK {
		t.Errorf("a row with no numbers: status = %d", rec.Code)
	}
	if env.docs.lastEdit.Quantity != "" {
		t.Errorf("a missing quantity must stay empty, got %q", env.docs.lastEdit.Quantity)
	}
}

func TestDeleteRowTypeAndVerify(t *testing.T) {
	env := reviewEnv(t)
	if rec := serve(env.router, http.MethodDelete, docPath+"/line-items/33333333-3333-3333-3333-333333333333", ""); rec.Code != http.StatusOK {
		t.Errorf("delete: %d", rec.Code)
	}
	if rec := serve(env.router, http.MethodPut, docPath+"/type", `{"docType":"delivery_note"}`); rec.Code != http.StatusOK {
		t.Errorf("type: %d %s", rec.Code, rec.Body.String())
	}
	if rec := serve(env.router, http.MethodPut, docPath+"/type", `{"docType":"credit_note"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a type we do not handle: %d, want 400", rec.Code)
	}
	rec := serve(env.router, http.MethodPost, docPath+"/verify", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"verified"`) {
		t.Errorf("verify: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVerifyNeedsATypeAndMissingThingsAre404(t *testing.T) {
	env := reviewEnv(t)
	env.docs.reviewErr = store.ErrNeedsType
	rec := serve(env.router, http.MethodPost, docPath+"/verify", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "document type") {
		t.Errorf("status %d body %s", rec.Code, rec.Body.String())
	}
	env.docs.reviewErr = store.ErrNotFound
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPut, "/fields/reference", `{"value":"x"}`},
		{http.MethodPut, "/line-items/abc", `{"description":"x"}`},
		{http.MethodDelete, "/line-items/abc", ""},
		{http.MethodPost, "/verify", ""},
		{http.MethodPut, "/type", `{"docType":"invoice"}`},
	} {
		if rec := serve(env.router, c.method, docPath+c.path, c.body); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404", c.method, c.path, rec.Code)
		}
	}
}

func TestStoreFailuresDoNotLeak(t *testing.T) {
	env := reviewEnv(t)
	env.docs.reviewErr = context.DeadlineExceeded
	rec := serve(env.router, http.MethodPut, docPath+"/fields/reference", `{"value":"x"}`)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "deadline") {
		t.Errorf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestARowsOwnPurchaseOrderIsPassedOnAndLimited(t *testing.T) {
	env := reviewEnv(t)
	rec := serve(env.router, http.MethodPut, docPath+"/line-items/33333333-3333-3333-3333-333333333333",
		`{"description":"Cement","poReference":"  PO-102 ","quantity":"50"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if env.docs.lastEdit.POReference != "PO-102" {
		t.Errorf("the store got %q, want the trimmed order number", env.docs.lastEdit.POReference)
	}
	before := len(env.docs.calls)
	long := `{"description":"Cement","poReference":"` + strings.Repeat("P", 101) + `"}`
	if rec := serve(env.router, http.MethodPost, docPath+"/line-items", long); rec.Code != http.StatusBadRequest {
		t.Errorf("an over-long order number: status = %d, want 400", rec.Code)
	}
	if len(env.docs.calls) != before {
		t.Errorf("a bad order number reached the store")
	}
	// Leaving it out is the normal case.
	if rec := serve(env.router, http.MethodPost, docPath+"/line-items", `{"description":"Cement"}`); rec.Code != http.StatusOK || env.docs.lastEdit.POReference != "" {
		t.Errorf("a row without one: status %d, got %q", rec.Code, env.docs.lastEdit.POReference)
	}
}
