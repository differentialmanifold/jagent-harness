package harness

import (
	"context"
	"database/sql"
	"time"
)

// The first rejection starts a window. Each subsequent rejection moves the
// lower bound forward. A provider deadline always overrides our estimate.
func quotaRetryAt(ctx context.Context, tx *sql.Tx, modelID string, at int64, hint time.Duration) (int64, error) {
	blockedUntil := at + hint.Milliseconds()
	var first, estimate int64
	err := tx.QueryRowContext(ctx, `INSERT INTO harness_evolution_quota(model_id,first_at,blocked_until)
	 VALUES($1,$2,$3) ON CONFLICT(model_id) DO UPDATE SET
	 first_at=CASE WHEN harness_evolution_quota.first_at=0 THEN $2 ELSE harness_evolution_quota.first_at END,
	 blocked_until=$3 RETURNING first_at,estimate_ms`, modelID, at, blockedUntil).Scan(&first, &estimate)
	if err != nil || hint > 0 {
		return blockedUntil, err
	}

	// Try the last observed recovery time. After a miss, space real retries
	// one, two, four minutes apart and so on, up to an hour between attempts.
	elapsed := at - first
	if estimate > elapsed {
		return first + max(estimate, time.Second.Milliseconds()), nil
	}
	delay := time.Minute.Milliseconds() + elapsed - estimate
	return at + min(delay, time.Hour.Milliseconds()), nil
}

// Estimate the reset midway between the last rejection (or stated reset)
// and the successful retry. Use its scheduled time to exclude queue delays.
func recordQuotaRecovery(ctx context.Context, tx *sql.Tx, modelID string, retryAt int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE harness_evolution_quota SET
	 estimate_ms=(blocked_until + $2)/2 - first_at, first_at=0, blocked_until=0
	 WHERE model_id=$1 AND first_at>0 AND blocked_until<=$2`, modelID, retryAt)
	return err
}
