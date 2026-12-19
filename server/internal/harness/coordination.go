package harness

import (
	"context"
	"log"
	"time"
)

// Local notifications remain the fast path. Recheck ready work once per
// instance, independent of the number of sleeping device connections.
func (s *Server) startCoordination(stop context.CancelFunc) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer stop()
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		since := now()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-tick.C:
				if s.slot != nil {
					ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
					err := s.slot.PingContext(ctx)
					cancel()
					if err != nil {
						if s.ctx.Err() == nil {
							log.Print("lost replica lock: ", err)
						}
						return
					}
				}
				current := now()
				if err := s.refreshWork(s.ctx, since-1000); err != nil {
					if s.ctx.Err() == nil {
						log.Print("refresh work: ", err)
					}
					continue
				}
				since = current
			}
		}
	}()
}

func (s *Server) refreshWork(ctx context.Context, since int64) error {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT owner,'device',device_id,'' FROM harness_runs WHERE phase='QUEUED' AND device_id<>''
 UNION ALL SELECT owner,'device',device_id,'' FROM harness_device_requests WHERE result='' AND expires>$1 AND retry_at<=$1
 UNION ALL SELECT owner,'session',id,'' FROM harness_sessions WHERE updated_at >= $2
 UNION ALL SELECT owner,'run',id,device_id FROM harness_runs WHERE cancelled AND phase IN ('RUNNING','CLAIMED')
 UNION ALL SELECT i.owner,'run',i.run,'' FROM harness_inbox i JOIN harness_agents a ON a.owner=i.owner AND a.id=i.agent
 WHERE i.status IN ('RUNNING','WAITING_REPAIR') AND NOT a.enabled`, now(), since)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var owner, kind, id, device string
		if err := rows.Scan(&owner, &kind, &id, &device); err != nil {
			return err
		}
		if kind != "run" {
			s.signal(key(owner, kind, id))
			continue
		}
		s.cancelRun(owner, id)
		if device != "" {
			s.signal(key(owner, "device", device))
		}
	}
	return rows.Err()
}
