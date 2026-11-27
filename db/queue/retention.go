package queue

import (
	"context"
	"time"

	gormio "gorm.io/gorm"
)

const (
	// How many abandoned items one collector pass deletes at most
	abandonedDeleteBatch = 1000
	// How long deleting a batch of abandoned items may take
	deleteAbandonedTimeout = time.Second * 10
)

// deleteAbandonedItems deletes up to abandonedDeleteBatch ABANDONED items
// abandoned longer than Config.AbandonedRetention ago. It reports whether the
// batch was full, so the collector comes back at once for the rest.
func (q *QueueHelper) deleteAbandonedItems(ctx context.Context) (bool, error) {
	if q.Config.AbandonedRetention <= 0 {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, deleteAbandonedTimeout)
	defer cancel()

	db := q.getDB(ctx)
	cutoff := time.Now().UTC().Add(-q.Config.AbandonedRetention)
	expired := db.Session(&gormio.Session{NewDB: true}).
		Table(q.Config.TableName).
		Select("id").
		Where("queue_status = ? AND last_modified_at < ?", stateAbandoned, cutoff).
		Limit(abandonedDeleteBatch)
	res := db.Table(q.Config.TableName).Where("id IN (?)", expired).Delete(&queueItem{})
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected > 0 {
		deletedAbandonedItemsTotal.WithLabelValues(q.Config.TableName).Add(float64(res.RowsAffected))
	}
	return res.RowsAffected == abandonedDeleteBatch, nil
}
