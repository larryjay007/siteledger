package agent

import "testing"

func sigOf(m *memSource) string {
	var docs []DocumentInfo
	for _, d := range m.docs {
		docs = append(docs, d)
	}
	return Signature(m.finding, m.purchase, docs)
}

func TestTheSignatureChangesWhenWhatTheAgentSawChanges(t *testing.T) {
	base := sigOf(scenarioB())
	if base == "" || base != sigOf(scenarioB()) {
		t.Fatal("the signature must be stable for the same data")
	}
	for name, change := range map[string]func(*memSource){
		"a confirmed quantity": func(m *memSource) { d := m.docs["doc-grn"]; d.Rows[0].Quantity = "93.0000"; m.docs["doc-grn"] = d },
		"a field value":        func(m *memSource) { d := m.docs["doc-grn"]; d.Fields[1].Value = "Counted twice"; m.docs["doc-grn"] = d },
		"a document's status":  func(m *memSource) { d := m.docs["doc-inv"]; d.Status = "ready_for_review"; m.docs["doc-inv"] = d },
		"a total":              func(m *memSource) { m.purchase.Rows[0].Received = str("93") },
		"the money":            func(m *memSource) { m.finding.AtStake.Amount = "76001" },
		"the finding's figure": func(m *memSource) { m.finding.Difference = "7" },
		"a question":           func(m *memSource) { m.purchase.Questions = []string{"a document is held out"} },
		"an outstanding date": func(m *memSource) {
			m.purchase.Outstanding = []OutstandingInfo{{Material: "x", Quantity: "1", Scheduled: str("2026-12-18")}}
		},
		"a document is added": func(m *memSource) { m.docs["doc-new"] = DocumentInfo{DocRef: DocRef{ID: "doc-new"}} },
	} {
		m := scenarioB()
		change(m)
		if sigOf(m) == base {
			t.Errorf("%s did not change the signature", name)
		}
	}
}

// What people do about a finding is not what the documents say, so it must not make an investigation stale.
func TestAPersonsDecisionDoesNotMakeAnInvestigationStale(t *testing.T) {
	m := scenarioB()
	base := sigOf(m)
	m.finding.Status = "explained"
	if sigOf(m) != base {
		t.Error("a status change made the investigation look out of date")
	}
	m.history = HistoryInfo{Notes: []NoteInfo{{Kind: "note", Text: "rang the store keeper"}}}
	if sigOf(m) != base {
		t.Error("a note made the investigation look out of date")
	}
}
