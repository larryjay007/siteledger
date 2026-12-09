package store

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

// investigationFixture makes a project with one discrepancy.
func investigationFixture(t *testing.T, s *Store, name string) (projectID, discID string) {
	t.Helper()
	ctx := context.Background()
	p, err := s.CreateProject(ctx, name, "")
	if err != nil {
		t.Fatal(err)
	}
	str := func(v string) *string { return &v }
	got, err := s.SyncDiscrepancies(ctx, p.ID, []Finding{finding("fp-"+name, "8 lengths differ", "high", str("92"), str("100"), str("8"))})
	if err != nil {
		t.Fatal(err)
	}
	return p.ID, got[0].ID
}

func finishWith(t *testing.T, s *Store, id, status string, calls int) {
	t.Helper()
	if err := s.FinishInvestigation(context.Background(), id, InvestigationResult{Status: status, Steps: json.RawMessage(`[]`), Facts: json.RawMessage(`[]`), CallsUsed: calls}); err != nil {
		t.Fatal(err)
	}
}

func TestAnInvestigationIsRecordedStepByStepAndFinished(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	pid, did := investigationFixture(t, s, "P")

	v, err := s.StartInvestigation(ctx, pid, did, "sig-1", "inv1", 6, 10)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != InvRunning || v.DataSignature != "sig-1" || v.PromptVersion != "inv1" || string(v.Report) != "null" || string(v.Steps) != "[]" || v.FinishedAt != nil || v.ProjectID != pid || v.DiscrepancyID != did {
		t.Fatalf("started = %+v", v)
	}

	if err := s.SaveInvestigationProgress(ctx, v.ID, InvestigationProgress{Steps: json.RawMessage(`[{"index":1}]`), Facts: json.RawMessage(`[{"id":"F1"}]`), CallsUsed: 1}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetInvestigation(ctx, pid, v.ID)
	if err != nil || got.Status != InvRunning || got.CallsUsed != 1 || string(got.Steps) != `[{"index": 1}]` {
		t.Fatalf("mid-run = %+v, %v", got, err)
	}

	err = s.FinishInvestigation(ctx, v.ID, InvestigationResult{Status: InvCompleted, Model: "gemini-x", Steps: json.RawMessage(`[{"index":1},{"index":2}]`),
		Facts: json.RawMessage(`[{"id":"F1"}]`), Report: json.RawMessage(`{"summary":"s"}`), CallsUsed: 3})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetInvestigation(ctx, pid, v.ID)
	if got.Status != InvCompleted || got.Model != "gemini-x" || got.CallsUsed != 3 || got.FinishedAt == nil || string(got.Report) != `{"summary": "s"}` {
		t.Fatalf("finished = %+v", got)
	}
	if string(got.Facts) != `[{"id": "F1"}]` {
		t.Errorf("facts = %s", got.Facts)
	}

	// A finished investigation cannot be changed by a late save or a second finish.
	_ = s.SaveInvestigationProgress(ctx, v.ID, InvestigationProgress{Steps: json.RawMessage(`[]`), Facts: json.RawMessage(`[]`), CallsUsed: 99})
	finishWith(t, s, v.ID, InvFailed, 99)
	again, _ := s.GetInvestigation(ctx, pid, v.ID)
	if again.Status != InvCompleted || again.CallsUsed != 3 || len(again.Steps) < 10 {
		t.Errorf("a finished investigation changed: %+v", again)
	}

	if err := s.FinishInvestigation(ctx, v.ID, InvestigationResult{Status: "great_success"}); err == nil {
		t.Error("an unknown ending must be refused")
	}
}

func TestOnlyOneInvestigationRunsAtATimeAnywhere(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p1, d1 := investigationFixture(t, s, "One")
	p2, d2 := investigationFixture(t, s, "Two")

	first, err := s.StartInvestigation(ctx, p1, d1, "s", "inv1", 6, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{p1, d1}, {p2, d2}} {
		if _, err := s.StartInvestigation(ctx, c[0], c[1], "s", "inv1", 6, 100); !errors.Is(err, ErrInvestigationBusy) {
			t.Errorf("a second run must be refused while one is running: %v", err)
		}
	}
	finishWith(t, s, first.ID, InvCompleted, 2)
	if _, err := s.StartInvestigation(ctx, p2, d2, "s", "inv1", 6, 100); err != nil {
		t.Errorf("after one ends another may start: %v", err)
	}
}

func TestManyRequestsAtOnceStartExactlyOneInvestigation(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	pid, did := investigationFixture(t, s, "P")
	var wg sync.WaitGroup
	var mu sync.Mutex
	started, busy, other := 0, 0, 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 100)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				started++
			case errors.Is(err, ErrInvestigationBusy):
				busy++
			default:
				other++
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if started != 1 || busy != 11 || other != 0 {
		t.Errorf("started %d busy %d other %d", started, busy, other)
	}
}

func TestTheDailyCapCountsTheLastTwentyFourHoursOnly(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	pid, did := investigationFixture(t, s, "P")

	a, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 10)
	if err != nil {
		t.Fatal(err)
	}
	finishWith(t, s, a.ID, InvCompleted, 5)
	// 5 used, and another run may use 6: 11 is over the cap of 10.
	if _, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 10); !errors.Is(err, ErrInvestigationCap) {
		t.Fatalf("want the cap, got %v", err)
	}
	if n, _ := s.InvestigationCallsToday(ctx); n != 5 {
		t.Errorf("calls today = %d", n)
	}
	// Exactly at the cap is allowed: 4 + 6 = 10.
	if _, err := pool.Exec(ctx, `UPDATE investigations SET calls_used = 4`); err != nil {
		t.Fatal(err)
	}
	b, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 10)
	if err != nil {
		t.Fatalf("exactly at the cap must be allowed: %v", err)
	}
	finishWith(t, s, b.ID, InvStoppedEarly, 6)
	// A day later the old calls no longer count.
	if _, err := pool.Exec(ctx, `UPDATE investigations SET created_at = now() - interval '25 hours'`); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.InvestigationCallsToday(ctx); n != 0 {
		t.Errorf("calls today = %d, want 0", n)
	}
	if _, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 10); err != nil {
		t.Errorf("a new day starts afresh: %v", err)
	}
}

func TestARunThatDiedIsNotMistakenForOneStillGoing(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	pid, did := investigationFixture(t, s, "P")
	v, _ := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 100)

	// Recently updated: still going.
	if _, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 100); !errors.Is(err, ErrInvestigationBusy) {
		t.Fatalf("%v", err)
	}
	// Silent for longer than any run can last: dead. It is marked so and a new run may start.
	if _, err := pool.Exec(ctx, `UPDATE investigations SET updated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 100); err != nil {
		t.Fatalf("a dead run must not block forever: %v", err)
	}
	old, _ := s.GetInvestigation(ctx, pid, v.ID)
	if old.Status != InvInterrupted || old.Reason == "" || old.FinishedAt == nil {
		t.Errorf("the dead run = %+v", old)
	}
}

func TestStartingTheServerInterruptsWhatWasRunning(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	pid, did := investigationFixture(t, s, "P")
	v, _ := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 100)
	n, err := s.InterruptRunningInvestigations(ctx)
	if err != nil || n != 1 {
		t.Fatalf("%d, %v", n, err)
	}
	got, _ := s.GetInvestigation(ctx, pid, v.ID)
	if got.Status != InvInterrupted || got.FinishedAt == nil {
		t.Errorf("%+v", got)
	}
	// Finished ones are left alone.
	w, _ := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 100)
	finishWith(t, s, w.ID, InvCompleted, 1)
	if n, _ := s.InterruptRunningInvestigations(ctx); n != 0 {
		t.Errorf("interrupted %d finished runs", n)
	}
	if after, _ := s.GetInvestigation(ctx, pid, w.ID); after.Status != InvCompleted {
		t.Errorf("%+v", after)
	}
}

func TestInvestigationsStayInsideTheirProject(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p1, d1 := investigationFixture(t, s, "One")
	p2, _ := investigationFixture(t, s, "Two")

	// Another project's discrepancy cannot be investigated through this project.
	if _, err := s.StartInvestigation(ctx, p2, d1, "s", "inv1", 6, 100); !errors.Is(err, ErrNotFound) {
		t.Errorf("starting on another project's discrepancy: %v", err)
	}
	if _, err := s.StartInvestigation(ctx, p1, "not-a-uuid", "s", "inv1", 6, 100); !errors.Is(err, ErrNotFound) {
		t.Errorf("a bad id: %v", err)
	}
	v, err := s.StartInvestigation(ctx, p1, d1, "s", "inv1", 6, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetInvestigation(ctx, p2, v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("reading another project's investigation: %v", err)
	}
	if _, err := s.GetInvestigation(ctx, p1, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a bad id: %v", err)
	}
	if l, err := s.ListInvestigations(ctx, p2, d1, 10); err != nil || len(l) != 0 {
		t.Errorf("listing through another project: %v %v", l, err)
	}
	if l, err := s.ListInvestigations(ctx, p1, "nope", 10); err != nil || len(l) != 0 {
		t.Errorf("a bad id lists nothing: %v %v", l, err)
	}
	if l, _ := s.ListInvestigations(ctx, p1, d1, 10); len(l) != 1 {
		t.Errorf("list = %d", len(l))
	}
}

func TestInvestigationsAreListedNewestFirstAndLimited(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	pid, did := investigationFixture(t, s, "P")
	var ids []string
	for i := 0; i < 3; i++ {
		v, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 1000)
		if err != nil {
			t.Fatal(err)
		}
		finishWith(t, s, v.ID, InvCompleted, 1)
		ids = append(ids, v.ID)
	}
	l, _ := s.ListInvestigations(ctx, pid, did, 10)
	if len(l) != 3 || l[0].ID != ids[2] || l[2].ID != ids[0] {
		t.Errorf("order: %v vs %v", []string{l[0].ID, l[1].ID, l[2].ID}, ids)
	}
	if l, _ := s.ListInvestigations(ctx, pid, did, 2); len(l) != 2 || l[0].ID != ids[2] {
		t.Errorf("limit: %d", len(l))
	}
}

func TestDeletingAProjectDeletesItsInvestigations(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	pid, did := investigationFixture(t, s, "P")
	if _, err := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM projects WHERE id = $1::uuid`, pid); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM investigations`).Scan(&n)
	if n != 0 {
		t.Errorf("%d investigations left behind", n)
	}
}

// A copy of a project is a new project with its own work. It does not carry the original's AI reports.
func TestACopyDoesNotCarryTheOriginalsInvestigations(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	pid, did := investigationFixture(t, s, "P")
	v, _ := s.StartInvestigation(ctx, pid, did, "s", "inv1", 6, 100)
	finishWith(t, s, v.ID, InvCompleted, 1)
	if _, err := pool.Exec(ctx, `UPDATE projects SET read_only = true WHERE id = $1::uuid`, pid); err != nil {
		t.Fatal(err)
	}
	cp, err := s.CopyProject(ctx, pid, "P (copy)", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM investigations WHERE project_id = $1::uuid`, cp.ID).Scan(&n)
	if n != 0 {
		t.Errorf("the copy has %d investigations", n)
	}
}
