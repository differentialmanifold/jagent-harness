package harness

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/schedule"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

// Dream's existing schedule is the single source of truth for its switch.
func (s *Server) agentSettings(c *request) (any, error) {
	ctx, owner := c.Context(), c.id()
	if err := s.ensurePrimaryAgent(ctx, owner); err != nil {
		return nil, err
	}
	if c.Method == http.MethodPost {
		var b struct {
			Agent   string
			Enabled *bool
		}
		if err := c.body(&b); err != nil {
			return nil, err
		}
		if b.Enabled == nil {
			return nil, invalid("Provide enabled")
		}
		err := store.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			switch b.Agent {
			case "review", "recovery":
				_, err := tx.ExecContext(ctx, "INSERT INTO harness_agent_settings(owner,"+b.Agent+") VALUES($1,$2) ON CONFLICT(owner) DO UPDATE SET "+b.Agent+"=$2", owner, *b.Enabled)
				return err
			case "dream":
				var t schedule.Task
				if err := tx.QueryRowContext(ctx, "SELECT revision,title,prompt,cron FROM harness_schedules WHERE owner=$1 AND agent=$2 AND id=$3", owner, primaryAgentID, schedule.DreamID).Scan(&t.Revision, &t.Title, &t.Prompt, &t.Cron); err != nil {
					return err
				}
				t.Enabled = *b.Enabled
				return schedule.Update(ctx, tx, owner, primaryAgentID, schedule.DreamID, t.Revision, t.Spec, time.Now())
			default:
				return invalid("Choose review, dream or recovery")
			}
		})
		if err != nil {
			return nil, err
		}
		s.signal("personal-work")
	}
	var review, recovery, dream bool
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(a.review,true),COALESCE(a.recovery,true),s.enabled
	 FROM harness_schedules s LEFT JOIN harness_agent_settings a ON a.owner=s.owner
	 WHERE s.owner=$1 AND s.agent=$2 AND s.id=$3`, owner, primaryAgentID, schedule.DreamID).Scan(&review, &recovery, &dream)
	return obj{"review": review, "recovery": recovery, "dream": dream, "learningEnabled": learningEnabled()}, err
}
