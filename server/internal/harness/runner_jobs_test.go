package harness

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func TestRunnerPollBatchesCancellations(t *testing.T) {
	f := newAuthFixture(t)
	c := &request{Request: httptest.NewRequestWithContext(t.Context(), "GET", "/poll", nil), user: store.User{ID: "local"}}
	add := func(owner, device, run, phase string, cancelled bool) {
		t.Helper()
		j := job{Device: device, Request: submission{Run: run, Session: run}}
		if _, err := f.db.Exec(`INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at)
			VALUES($1,$2,$2,$3,$4,$5,$6,'','[]',0)`, owner, run, device, phase, cancelled, jsonString(j)); err != nil {
			t.Fatal(err)
		}
	}
	add("local", "machine", "active", "CLAIMED", false)
	add("local", "machine", "done", "COMPLETED", false)
	add("local", "machine", "next", "QUEUED", false)
	add("local", "other", "elsewhere", "CLAIMED", true)
	add("other", "machine", "private", "CLAIMED", true)
	active := map[string]bool{"active": true, "done": true, "private": true, "elsewhere": true, "unknown": true}
	want := []string{"done"}
	for i := range 260 {
		run := fmt.Sprintf("cancel_%03d", i)
		active[run] = true
		add("local", "machine", run, "CLAIMED", true)
		want = append(want, run)
	}
	slices.Sort(want)
	for _, available := range []bool{false, true} {
		out := obj{}
		if err := f.s.pollJobs(c, "machine", active, available, out); err != nil {
			t.Fatal(err)
		}
		got, _ := out["cancelledRuns"].([]string)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("incorrect cancellations: %v", got)
		}
		j, ok := out["job"].(job)
		if ok != available || ok && (j.Request.Run != "next" || j.Status != "CLAIMED") {
			t.Fatalf("available=%v, unexpected job: %+v", available, j)
		}
	}
}
