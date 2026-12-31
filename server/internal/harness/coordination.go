package harness

import (
	"context"
	"log"
	"strings"
	"time"
)

// Local notifications remain the fast path. Recheck ready work once per
// instance, independent of the number of sleeping device connections.
func (s *Server) startCoordination() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		sweep := time.NewTicker(15 * time.Second)
		defer sweep.Stop()
		since := now()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-sweep.C:
				if err := s.reconcile(s.ctx); err != nil && s.ctx.Err() == nil {
					log.Printf("instance recovery: %v", err)
				}
			case <-tick.C:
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
	// Skip work that has no local consumer. A released exchange remains
	// CLAIMED while the device reconciles its journal.
	s.mu.Lock()
	running := len(s.running) > 0
	var devices, streams bool
	for k := range s.waiting {
		devices = devices || strings.Contains(k, "\x00device\x00")
		streams = streams || strings.Contains(k, "\x00session\x00")
		if devices && streams {
			break
		}
	}
	s.mu.Unlock()
	if !running && !devices && !streams {
		return nil
	}

	rows, err := s.db.QueryContext(ctx, `SELECT owner,'device',device_id,id FROM harness_runs
 WHERE $3 AND device_id<>'' AND phase IN ('QUEUED','CLAIMED') AND worker_id='' AND NOT cancelled
 UNION ALL SELECT owner,'device',device_id,'' FROM harness_device_requests WHERE $3 AND result='' AND expires>$1 AND retry_at<=$1
 UNION ALL SELECT owner,'session',id,'' FROM harness_sessions WHERE $4 AND updated_at >= $2
 UNION ALL SELECT owner,'run',id,device_id FROM harness_runs WHERE ($3 OR $5) AND cancelled AND phase IN ('RUNNING','CLAIMED')
 UNION ALL SELECT i.owner,'run',i.run,'' FROM harness_inbox i JOIN harness_agents a ON a.owner=i.owner AND a.id=i.agent
 WHERE $5 AND i.status IN ('RUNNING','WAITING_REPAIR') AND (
   (i.source<>'EVOLUTION' AND NOT a.enabled) OR
   (i.source='EVOLUTION' AND (NOT EXISTS (SELECT 1 FROM harness_evolution WHERE enabled)
     OR (NOT `+proactiveEnabled+` AND EXISTS (SELECT 1 FROM harness_evolution_entries e
       WHERE e.id=i.id AND e.author='Harness' AND e.kind IN ('review','research'))))))`, now(), since, devices, streams, running)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var owner, kind, id, related string
		if err := rows.Scan(&owner, &kind, &id, &related); err != nil {
			return err
		}
		if kind != "run" {
			s.notify(key(owner, kind, id), related)
			continue
		}
		s.cancelRun(owner, id)
		if related != "" {
			s.signal(key(owner, "device", related))
		}
	}
	return rows.Err()
}
