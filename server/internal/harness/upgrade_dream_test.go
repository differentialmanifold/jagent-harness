package harness

import (
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/schedule"
)

// ensureMain writes the built-in Dream schedule. For an account that already
// had mainbot before schedules shipped the mainbot INSERT is a no-op, so the
// schedule must not depend on that insert: DispatchDue only reads existing
// harness_schedules rows.
func TestExistingMainbotAccountStartsDreaming(t *testing.T) {
	f := newAuthFixture(t)
	ctx := t.Context()
	if _, err := f.db.Exec(`INSERT INTO harness_agents(owner,id,revision,profile,enabled) VALUES('local',$1,1,$2,true)`,
		mainbot, jsonString(agentProfile{ID: mainbot, Name: "mainbot", Disabled: []string{}, Revision: 1, Enabled: true})); err != nil {
		t.Fatal(err)
	}
	dream := func() (n int, at string, on bool) {
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM harness_schedules WHERE owner='local' AND id=$1`, schedule.DreamID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			if err := f.db.QueryRow(`SELECT daily_at,enabled FROM harness_schedules WHERE owner='local' AND id=$1`, schedule.DreamID).Scan(&at, &on); err != nil {
				t.Fatal(err)
			}
		}
		return n, at, on
	}

	// The first personal request after the upgrade.
	if err := f.s.ensureMain(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	if n, at, on := dream(); n != 1 || at != "03:00" || !on {
		t.Fatalf("built-in Dream schedule for an existing mainbot account: %d schedules (want 1) at %q enabled=%v", n, at, on)
	}
	if err := schedule.DispatchDue(ctx, f.db, time.Now().Add(24*time.Hour), true, f.s.dispatchSchedule); err != nil {
		t.Fatal(err)
	}
	var runs int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM harness_inbox WHERE owner='local' AND source=$1`, dreamSource).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatalf("%d dream runs dispatched after 24h (want 1)", runs)
	}

	// Later requests neither duplicate the schedule nor undo edits to it.
	if _, err := f.db.Exec(`UPDATE harness_schedules SET daily_at='04:00',enabled=false WHERE owner='local' AND id=$1`, schedule.DreamID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ensureMain(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	if n, at, on := dream(); n != 1 || at != "04:00" || on {
		t.Fatalf("Dream schedule after a later request: %d schedules (want 1) at %q enabled=%v (want edited values kept)", n, at, on)
	}
}
