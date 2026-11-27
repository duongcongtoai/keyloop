package queue

import (
	"context"
	"errors"
	"fmt"
	"time"

	gormio "gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrLeaseLost is returned when a delivery is no longer the one holding its
// queue item: the item was finished, requeued or reclaimed, or handed to
// another worker since.
var ErrLeaseLost = errors.New("queue: lease lost")

// ErrLeaseExpired is the error the garbage collector finalizes an item whose
// lease expired with. OnAbandonTx and OnAbandoned get it as the cause when the
// expiry ends the item.
var ErrLeaseExpired = errors.New("queue: lease expired")

// errReclaimed is the error an item reclaimed with Reclaim is finalized with.
var errReclaimed = errors.New("reclaimed: its worker stopped while the item was in progress")

// RenewLease pushes the expiry of a delivered item out to now+d, if it is still
// that delivery: IN_PROGRESS with the same attempt. A worker that renews its
// lease this way learns when it has lost it (ErrLeaseLost) and can stop, rather
// than keep running while the item is requeued or processed elsewhere.
//
// ExtendLease checks only that the item is IN_PROGRESS, which is also true
// after another worker picked it up again.
func (q *QueueHelper) RenewLease(ctx context.Context, item WorkItem, d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("lease extension must be positive, got %s", d)
	}

	ctx, cancel := context.WithTimeout(ctx, extendLeaseTimeout)
	defer cancel()

	now := time.Now().UTC()
	res := q.getDB(ctx).
		Table(q.Config.TableName).
		Where("id = ? AND queue_status = ? AND attempts = ?", item.ID, stateInProgress, item.Attempts-1).
		Updates(map[string]any{
			"expires_at":       now.Add(d),
			"last_modified_at": now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrLeaseLost
	}
	return nil
}

// Reclaim returns a delivery whose worker stopped without finishing it, such as
// one that died with its container, to the queue after delay. It is finalized
// like a failed attempt: attempts is incremented, and an item that reached
// MaxAttempts is abandoned (the abandon hooks run).
//
// It acts only if the item is still that delivery: IN_PROGRESS with the same
// attempt. Every other way a lease ends changes one or the other, so if the
// garbage collector or another worker got there first, Reclaim does nothing and
// reports false.
func (q *QueueHelper) Reclaim(ctx context.Context, item WorkItem, delay time.Duration) (bool, error) {
	return q.ReclaimCause(ctx, item, RetryAfter(errReclaimed, delay))
}

// ReclaimCause is Reclaim for a caller that knows why the worker stopped: the
// delivery is finalized as if the worker had returned cause. A RetryAfter
// requeues it after that delay, a Permanent abandons it at once, and any other
// error waits the backoff. A nil cause is refused, since it would finish the
// item.
func (q *QueueHelper) ReclaimCause(ctx context.Context, item WorkItem, cause error) (bool, error) {
	if cause == nil {
		return false, errors.New("queue: reclaim needs the cause of the failed attempt")
	}
	ctx, cancel := context.WithTimeout(ctx, doFinalizeTimeout)
	defer cancel()

	reclaimed := false
	err := q.transaction(ctx, func(ctx context.Context, tx *gormio.DB) error {
		var found queueItem
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Table(q.Config.TableName).
			Where("id = ? AND queue_status = ? AND attempts = ?", item.ID, stateInProgress, item.Attempts-1).
			First(&found).Error
		if errors.Is(err, gormio.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := q.finalizeItem(ctx, found, cause, time.Now().UTC()); err != nil {
			return err
		}
		reclaimed = true // only once the change is made; a rolled-back one is not a reclaim
		return nil
	})
	return reclaimed, err
}

// expiredError is the error an expired item is finalized with: a RetryAfter
// when ExpiredRetryDelay is set, so it waits that long instead of the backoff.
func (q *QueueHelper) expiredError(err error) error {
	if q.Config.ExpiredRetryDelay > 0 {
		return RetryAfter(err, q.Config.ExpiredRetryDelay)
	}
	return err
}
