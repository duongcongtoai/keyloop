package queue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	gormio "gorm.io/gorm"
	"gorm.io/gorm/clause"

	mh "github.com/duongcongtoai/helper/metrics"
)

// Config for queue helper
type Config struct {
	// name of the queue table on which operation will be performed
	TableName string
	// MaxAttempts is how many attempts an item gets: once that many have
	// failed, it is abandoned (OnAbandon runs). Defaults to 11: the first
	// attempt and ten retries.
	MaxAttempts int
	// set expiration time, if service sets this it will be added to starts_at to set expires_at.
	// Defaults to 1h
	QueueItemExpiration time.Duration
	// The maximum time a single worker run is allowed to take.
	// Defaults to 30m.
	MaxWorkerDuration time.Duration
	// If set to true, the Run method will not process any queue items.
	DontProcessQueueItems bool
	// Number of processing loops that run concurrently.
	// Defaults to 1.
	Concurrency int

	// The three settings below tune how the garbage collector reclaims an
	// IN_PROGRESS item whose lease expired. The defaults suit a worker that
	// never renews its lease: its item can still be running past expires_at, so
	// the collector waits an hour before reclaiming it. A worker that renews its
	// lease with RenewLease can shorten all three, because an expired lease then
	// proves the worker is gone.

	// How often the garbage collector looks for expired items.
	// Defaults to 5 minutes.
	GarbageCollectionInterval time.Duration
	// How long past its expiry an IN_PROGRESS item is left alone, as a margin
	// for clock skew and a worker still finishing. Defaults to 1 hour.
	ExpiredGracePeriod time.Duration
	// How long a reclaimed item waits before it runs again. Defaults to the
	// retry backoff: 2^attempts minutes, capped at an hour. It is also how long
	// the collector waits before it tries again an expired item it could not
	// finalize (GarbageCollectionInterval when unset).
	ExpiredRetryDelay time.Duration
	// How long the garbage collector keeps an ABANDONED item, counted from
	// when it was abandoned, before it deletes it. A late result for a deleted
	// item is dropped, as for any item that is gone. Zero keeps abandoned
	// items forever.
	AbandonedRetention time.Duration

	// WakeOnEnqueue makes Enqueue, and a requeue without delay, send a
	// PostgreSQL NOTIFY on a channel named after the table, and Run listen on
	// it: an idle worker then polls at once instead of after its backoff. The
	// notification is only a hint; items are claimed as before, so a lost one
	// costs latency (up to MaxPollInterval), never an item. Producer and
	// worker must both set it. Off by default.
	//
	// CONNECTION LIMIT NOTICE:
	// Each queue listener holds one dedicated persistent connection open via
	// LISTEN, outside the GORM pool. Enabling this across many services or
	// scaling processor replicas can exhaust the database connection limit.
	// Keep it opt-in for latency-critical pipelines, scale idle workers to zero,
	// and monitor active connections before enabling it broadly.
	WakeOnEnqueue bool
	// MaxPollInterval caps the backoff between polls of an idle worker. It is
	// also the fallback for everything a notification does not cover: delayed
	// items, and notifications lost while the listener reconnects.
	// Defaults to 30 seconds.
	MaxPollInterval time.Duration

	// DisableStatsCollection stops the background goroutine that polls
	// queue statistics from the database (collectStats). Useful for autoscaled
	// worker pods where the backend deployment already exposes queue depth metrics.
	DisableStatsCollection bool
	// StatsInterval is how often queue statistics are read from the database
	// (three counts) and published to the metrics and the WithStats callback.
	// An autoscaler reading those metrics sees a new item no sooner than this.
	// Defaults to 30 seconds.
	StatsInterval time.Duration
}

// Dependencies for queue helper
type Dependencies struct {
	// DB for doing operation on database
	DB *gormio.DB
	// Log for the service
	Log zerolog.Logger
	// Optional callback invoked synchronously when an item is abandoned after
	// reaching MaxAttempts or failing permanently. Should be lightweight and
	// non-blocking; consumers should dispatch async work or use their own context
	// if performing external I/O.
	OnAbandon func(WorkItem)
	// Optional callback invoked inside the transaction that abandons an item,
	// after the item is marked ABANDONED. tx is that transaction, and ctx
	// carries it, so Enqueue with ctx writes in it too. An error rolls the
	// transaction back: the item stays as it was, and is finalized again by its
	// worker's retries or later by the garbage collector. cause is the
	// attempt's error for a permanent failure, ErrLeaseExpired for an expired
	// lease, and ErrMaxAttempts (wrapping the attempt's error) otherwise.
	OnAbandonTx func(ctx context.Context, tx *gormio.DB, item WorkItem, cause error) error
	// Optional callback invoked once the transaction that abandoned an item
	// committed, never after a rollback. cause is as for OnAbandonTx. ctx is
	// not cancelled with the queue; set a deadline for external I/O.
	OnAbandoned func(ctx context.Context, item WorkItem, cause error)
}

// Queue statistics
type Stats struct {
	// Total items in queue
	Total int64
	// Waiting items in queue
	Waiting int64
	// In progress items in queue
	InProgress int64
	// OldestWaiting is when the oldest item still waiting to be executed was
	// enqueued, or the zero time when nothing is waiting.
	//
	// Depth alone cannot tell a busy queue from a stuck one: 40 items with an
	// oldest of three minutes is healthy, 3 items with an oldest of six hours is
	// an incident. This is the difference.
	OldestWaiting time.Time
}

// OldestWaitingAge is how long the oldest waiting item has been waiting, in
// seconds, or 0 when nothing is waiting.
func (s Stats) OldestWaitingAge() float64 {
	if s.OldestWaiting.IsZero() {
		return 0
	}
	if age := time.Since(s.OldestWaiting).Seconds(); age > 0 {
		return age
	}
	return 0
}

// Callback when queue statistics are updated.
type StatsCallback func(Stats)

// QueueHelper defines the helper that manages queue operations.
type QueueHelper struct {
	// Config controls queue behaviour.
	Config Config
	// Dependencies supplies the database, logger, and metrics hooks.
	Dependencies Dependencies

	// wakes the idle processing loops (WakeOnEnqueue)
	waker waker
}

const (
	// How long is an Enqueue DB transaction is allowed to take
	enqueueTimeout = time.Second * 10
	// How long is a getNext DB transaction is allowed to take
	getNextTimeout = time.Second * 5
	// How long are getStats DB actions allowed to take
	getStatsTimeout = time.Second * 15
	// How long finalizing a result may take in the database
	doFinalizeTimeout = time.Second * 15
	// How long are finalizeFirstExpiredInProgressItem DB actions allowed to take
	finalizeFirstExpiredInProgressItemTimeout = time.Second * 10
	// Timeout for extending the lease of an in-progress item.
	extendLeaseTimeout = time.Second * 5
)

// New creates a new instance of QueueHelper.
func New(config Config, deps Dependencies) (*QueueHelper, error) {
	if deps.DB == nil {
		return nil, fmt.Errorf("DB cannot be nil")
	}
	if config.TableName == "" {
		return nil, fmt.Errorf("TableName cannot be empty")
	}
	if config.QueueItemExpiration <= 0 {
		config.QueueItemExpiration = defaultQueueItemExpiration // sets to 1 hour
	}
	if config.MaxAttempts <= 0 {
		config.MaxAttempts = defaultMaxAttempts
	}
	if config.MaxWorkerDuration <= 0 {
		config.MaxWorkerDuration = defaultMaxWorkerDuration
	}
	if config.Concurrency <= 0 {
		config.Concurrency = 1
	}
	if config.GarbageCollectionInterval <= 0 {
		config.GarbageCollectionInterval = garbageCollectionInterval
	}
	if config.ExpiredGracePeriod <= 0 {
		config.ExpiredGracePeriod = defaultExpiredGracePeriod
	}
	if config.MaxPollInterval <= 0 {
		config.MaxPollInterval = maxLoopInterval
	}
	if config.StatsInterval <= 0 {
		config.StatsInterval = statsInterval
	}
	if config.WakeOnEnqueue && len(config.TableName) > maxChannelNameLength {
		return nil, fmt.Errorf("WakeOnEnqueue: TableName %q is longer than a notification channel name may be (%d bytes)",
			config.TableName, maxChannelNameLength)
	}

	qh := &QueueHelper{
		Config:       config,
		Dependencies: deps,
	}
	return qh, nil
}

// Option passed to Enqueue.
type EnqueueOption func(*queueItem)

// Option to set a do-not-execute-before time.
func WithDoNotExecuteBefore(doNotExecuteBefore time.Time) EnqueueOption {
	return func(qi *queueItem) {
		if !doNotExecuteBefore.IsZero() {
			utcTime := doNotExecuteBefore.UTC()
			qi.DoNotExecuteBefore = &utcTime
		}
	}
}

// Option to set a priority
func WithPriority(priority int16) EnqueueOption {
	return func(qi *queueItem) {
		qi.Priority = priority
	}
}

// Type used for transaction field in context.Context
type gormTransactionDB struct{}

// Key used for transaction field in context.Context
var dbTransactionKey gormTransactionDB

// WithTx returns a context that makes the queue write in tx: an item that
// Enqueue adds with it exists only once tx commits, and not at all if tx rolls
// back. The other calls taking a context use tx too.
func WithTx(ctx context.Context, tx *gormio.DB) context.Context {
	return context.WithValue(ctx, dbTransactionKey, tx)
}

// Gets the DB from context of dependencies
func (q *QueueHelper) getDB(ctx context.Context) *gormio.DB {
	if db, ok := ctx.Value(dbTransactionKey).(*gormio.DB); ok {
		return db.WithContext(ctx) // the caller's deadline applies inside the transaction too
	}
	return q.Dependencies.DB.WithContext(ctx)
}

// Type used for the after-commit functions in context.Context
type afterCommitKey struct{}

// transaction runs fn in a transaction, nested in the caller's (WithTx) if
// there is one. fn's ctx carries the transaction. The functions fn registers
// with afterCommit run once the transaction committed, with ctx no longer
// cancelled and without the transaction.
func (q *QueueHelper) transaction(ctx context.Context, fn func(ctx context.Context, tx *gormio.DB) error) error {
	var after []func(context.Context)
	if err := q.getDB(ctx).Transaction(func(tx *gormio.DB) error {
		ctx := context.WithValue(WithTx(ctx, tx), afterCommitKey{}, &after)
		return fn(ctx, tx)
	}); err != nil {
		return err
	}
	for _, f := range after {
		f(context.WithoutCancel(ctx))
	}
	return nil
}

// afterCommit runs f once the transaction in ctx, opened by transaction,
// committed; outside such a transaction it runs f at once.
func afterCommit(ctx context.Context, f func(context.Context)) {
	if after, ok := ctx.Value(afterCommitKey{}).(*[]func(context.Context)); ok {
		*after = append(*after, f)
		return
	}
	f(context.WithoutCancel(ctx))
}

// Enqueue inserts a new item into the queue.
// Caller may provide a DoNotExecuteBefore time to delay execution.
// With a context from WithTx, the item is written in that transaction.
func (q *QueueHelper) Enqueue(ctx context.Context, reqLogger zerolog.Logger, recordID string, options ...EnqueueOption) error {
	log := reqLogger.With().
		Str("func", "Enqueue").
		Str("record_id", recordID).
		Logger()

	ctx, cancel := context.WithTimeout(ctx, enqueueTimeout)
	defer cancel()

	now := time.Now().UTC()
	item := queueItem{
		ID:             uuid.NewString(),
		RecordID:       recordID,
		QueueStatus:    stateQueued,
		CreatedAt:      now,
		LastModifiedAt: now,
	}
	for _, opt := range options {
		// We remove a ref variable in favor of options.
		// So we can expect code is passing a nil value.
		if opt != nil {
			opt(&item)
		}
	}

	// Look for queued record with same record ID.
	// If not found, add a new one.
	newItem := false
	if err := q.getDB(ctx).Transaction(func(tx *gormio.DB) error {
		// Try to find existing record
		var found queueItem
		if err := tx.Table(q.Config.TableName).
			Where("record_id = ? AND queue_status = ?", item.RecordID, stateQueued).
			First(&found).Error; err != nil {
			if errors.Is(err, gormio.ErrRecordNotFound) {
				// no item available, we should create a new one
				// Fallthrough
			} else {
				// Query failed
				return err
			}
		} else {
			// Found item with same record-id
			// Update do_not_execute_before & priority
			if err := tx.Table(q.Config.TableName).
				Where("id = ?", found.ID).
				Updates(map[string]any{
					"do_not_execute_before": item.DoNotExecuteBefore,
					"priority":              item.Priority,
					"last_modified_at":      now,
				}).Error; err != nil {
				log.Debug().Err(err).Msg("Failed to update do_not_execute_before of found item")
				return err
			}
			// We're done
			return q.notifyIfRunnable(tx, item.DoNotExecuteBefore, now)
		}

		// We should create a new item
		if err := tx.Table(q.Config.TableName).
			Create(&item).Error; err != nil {
			log.Error().Err(err).Msg("failed to add record")
			return err
		}
		newItem = true
		return q.notifyIfRunnable(tx, item.DoNotExecuteBefore, now)
	}); err != nil {
		log.Debug().Err(err).Msg("Enqueue DB logic failed")
		return err
	}

	if newItem {
		enqueuedQueueItemsTotal.WithLabelValues(q.Config.TableName, priorityLabel(item.Priority)).Inc()
	}

	log.Info().Msg("added record")
	return nil
}

// getNext fetches the next available item for processing.
// Returns nil, if no item available.
func (q *QueueHelper) getNext(ctx context.Context) (*WorkItem, error) {
	log := q.Dependencies.Log.With().Str("func", "getNext").Logger()

	ctx, cancel := context.WithTimeout(ctx, getNextTimeout)
	defer cancel()

	var item queueItem
	now := time.Now().UTC()

	err := q.Dependencies.DB.WithContext(ctx).Transaction(func(tx *gormio.DB) error {
		// Single atomic operation: find, claim, and return in one query
		query := `
			UPDATE ` + q.Config.TableName + `
			SET
				queue_status = ?,
				started_at = ?,
				expires_at = ?,
				last_modified_at = ?
			WHERE id = (
				SELECT id
				FROM ` + q.Config.TableName + `
				WHERE queue_status = ?
				  AND (do_not_execute_before IS NULL OR do_not_execute_before <= ?)
				  AND record_id NOT IN (
					  SELECT record_id
					  FROM ` + q.Config.TableName + `
					  WHERE queue_status = ?
				  )
				ORDER BY priority DESC, created_at ASC
				LIMIT 1
				FOR UPDATE
			)
			AND queue_status = ?
			RETURNING *
		`

		if err := tx.Raw(
			query,
			stateInProgress, now, now.Add(q.Config.QueueItemExpiration), now,
			stateQueued, now,
			stateInProgress,
			stateQueued,
		).Scan(&item).Error; err != nil {
			return err
		}

		// No item found (queue empty or all record_ids already IN_PROGRESS)
		if item.ID == "" {
			return nil
		}

		// Remove all other work items with same record ID in Queued state
		if err := tx.Table(q.Config.TableName).
			Where("record_id = ? AND queue_status = ? AND id != ? AND (do_not_execute_before IS NULL OR do_not_execute_before <= ?)", item.RecordID, stateQueued, item.ID, now).
			Delete(&queueItem{}).Error; err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		log.Error().Err(err).Msg("failed to get next record")
		return nil, err
	}

	if item.ID == "" {
		log.Debug().Msg("record not found")
		return nil, nil
	}

	log.Debug().Str("record_id", item.RecordID).Msg("record found")
	priority := priorityLabel(item.Priority)
	jobQueueWaitTimeSeconds.WithLabelValues(q.Config.TableName, priority).Observe(time.Since(item.CreatedAt).Seconds())
	startedQueueItemsTotal.WithLabelValues(q.Config.TableName, priority).Inc()
	// attempts is incremented on requeue, so a first delivery reads 0 here.
	return &WorkItem{ID: item.ID, RecordID: item.RecordID, Attempts: item.Attempts + 1, Priority: item.Priority}, nil
}

// ExtendLease pushes the expiry of an in-progress queue item out to now+d.
// A worker calls it while a long-running job is still making progress, so the
// garbage collector does not reclaim the item underneath it. This lets a single
// job outlive QueueItemExpiration, which is configured per queue and would
// otherwise cap every job in that queue at the same duration.
//
// Extending an item that is not IN_PROGRESS is an error: it means the caller
// believes it holds a lease it does not hold.
//
// A non-positive duration is rejected.
func (q *QueueHelper) ExtendLease(ctx context.Context, queueID string, d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("lease extension must be positive, got %s", d)
	}

	ctx, cancel := context.WithTimeout(ctx, extendLeaseTimeout)
	defer cancel()

	now := time.Now().UTC()
	res := q.getDB(ctx).
		Table(q.Config.TableName).
		Where("id = ? AND queue_status = ?", queueID, stateInProgress).
		Updates(map[string]any{
			"expires_at":       now.Add(d),
			"last_modified_at": now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("queue item %q is not in progress", queueID)
	}
	return nil
}

// getStats fetches queue statistics.
func (q *QueueHelper) getStats(ctx context.Context) (Stats, error) {
	log := q.Dependencies.Log.With().Str("func", "getStats").Logger()

	ctx, cancel := context.WithTimeout(ctx, getStatsTimeout)
	defer cancel()

	var stats Stats

	// Lookup all items that are waiting to be executed on
	now := time.Now().UTC()
	waiting := q.Dependencies.DB.WithContext(ctx).Table(q.Config.TableName).
		Where("queue_status = ? AND (do_not_execute_before IS NULL OR do_not_execute_before <= ?)",
			stateQueued, now)
	if err := waiting.Session(&gormio.Session{}).Count(&stats.Waiting).Error; err != nil {
		log.Debug().Err(err).Msg("Count (waiting) failed")
		return Stats{}, err
	}

	// When did the oldest of them arrive? Scanning into a nullable column keeps
	// an empty queue from erroring; it simply leaves OldestWaiting zero.
	var oldest sql.NullTime
	if err := waiting.Session(&gormio.Session{}).
		Select("MIN(created_at)").Scan(&oldest).Error; err != nil {
		log.Debug().Err(err).Msg("Min (oldest waiting) failed")
		return Stats{}, err
	}
	if oldest.Valid {
		stats.OldestWaiting = oldest.Time.UTC()
	}

	// Lookup all items that are in progress
	if err := q.Dependencies.DB.WithContext(ctx).Table(q.Config.TableName).
		Where("queue_status = ? AND expires_at > ?", stateInProgress, now).
		Count(&stats.InProgress).Error; err != nil {
		log.Debug().Err(err).Msg("Count (in-progress) failed")
		return Stats{}, err
	}

	// Fetch total number of items in the queue
	if err := q.Dependencies.DB.WithContext(ctx).Table(q.Config.TableName).
		Count(&stats.Total).Error; err != nil {
		log.Debug().Err(err).Msg("Count (total) failed")
		return Stats{}, err
	}

	return stats, nil
}

// Options for run
type RunOptions struct {
	onStats         StatsCallback
	cancelWorkerCtx bool
	workerCtx       context.Context
}

// Type of function that is called to configure run options
type RunOption func(*RunOptions)

// Run option, that configures a callback for queue statistics.
func WithStats(cb StatsCallback) RunOption {
	return func(ro *RunOptions) {
		ro.onStats = cb
	}
}

// WithWorkerCancellation makes a shutdown of the Run context cancel the context
// the worker is running under, so a job in flight is interrupted rather than
// left running against a pod that is going away.
//
// It is opt-in because it changes what a worker sees, and a worker that records
// its own failure state through the context it was given would then fail to
// record it -- exactly when the record matters most. Before adopting this,
// detach those writes with context.WithoutCancel or context.Background.
//
// Without it, the worker keeps the detached context it has always had: the loop
// stops fetching new work on shutdown, but a running job continues until it
// finishes or reaches Config.MaxWorkerDuration.
//
// Queue bookkeeping does not depend on this setting. Finalisation always runs on
// a background context so an outcome is recorded either way.
func WithWorkerCancellation() RunOption {
	return func(ro *RunOptions) {
		ro.cancelWorkerCtx = true
	}
}

// workerBase is the context workers descend from: WithWorkerContext's, Run's
// under WithWorkerCancellation, or a detached one by default.
func (ro RunOptions) workerBase(outerCtx context.Context) context.Context {
	switch {
	case ro.workerCtx != nil:
		return ro.workerCtx
	case ro.cancelWorkerCtx:
		return outerCtx
	}
	return context.Background()
}

// WithWorkerContext makes each worker's context descend from ctx instead of
// Run's. Run's context then only stops fetching: when it ends, Run takes no
// new item and waits for its running workers, which end with ctx. A service
// uses it to stop taking work at SIGTERM while the jobs it holds run until its
// shutdown proper. It takes precedence over WithWorkerCancellation.
func WithWorkerContext(ctx context.Context) RunOption {
	return func(ro *RunOptions) {
		ro.workerCtx = ctx
	}
}

// Run starts a loop that continuously fetches and processes queue items.
func (q *QueueHelper) Run(outerCtx context.Context, worker func(context.Context, WorkItem) error,
	options ...RunOption) error {
	log := q.Dependencies.Log.With().
		Str("func", "Run").
		Logger()

	// Collect options
	opts := RunOptions{}
	for _, opt := range options {
		opt(&opts)
	}

	// Start collecting stats
	if !q.Config.DisableStatsCollection {
		go q.collectStats(outerCtx, opts.onStats)
	}

	// Check if we should process queue items
	if q.Config.DontProcessQueueItems {
		// Wait until context canceled
		<-outerCtx.Done()
		return nil
	}

	// Start garbage collection
	wg := sync.WaitGroup{}
	// Listen for new items, so idle loops start them at once
	if q.Config.WakeOnEnqueue {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.listen(outerCtx)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		q.collectGarbage(outerCtx)
	}()

	// Start processing loops
	for i := 0; i < q.Config.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.processQueueItems(outerCtx, log, worker, opts.workerBase(outerCtx))
		}()
	}
	wg.Wait()
	return nil
}

// processQueueItems fetches items one at a time and runs the worker on each,
// until ctx ends.
//
// Two contexts with different lifetimes are involved, as in net/http, where
// Server.Shutdown stops accepting connections while each request's context
// descends from Server.BaseContext:
//   - ctx is the loop's: once it ends, no further item is fetched, and the
//     loop returns when the item in hand, if any, is done.
//   - workerBase is what each item's context descends from, with
//     Config.MaxWorkerDuration as its deadline: it decides when a running
//     worker is cancelled. Run passes context.Background by default, its own
//     context under WithWorkerCancellation, and the given one under
//     WithWorkerContext (RunOptions.workerBase).
func (q *QueueHelper) processQueueItems(ctx context.Context, log zerolog.Logger, worker func(context.Context, WorkItem) error,
	workerBase context.Context) error {
	// Process queue items until context is canceled.
	delay := minLoopInterval
	// poll gets the next item, if any, and runs the worker on it.
	poll := func() {
		innerCtx, cancel := context.WithTimeout(workerBase, q.Config.MaxWorkerDuration)
		defer cancel()

		// Get next record (if any)
		item, err := q.getNext(innerCtx)
		if err != nil || item == nil || item.RecordID == "" {
			// Increment delay (up till max)
			delay = min(q.Config.MaxPollInterval, time.Duration(float64(delay)*1.5))
			return
		}

		// Catch panics
		workerStart := time.Now()
		err = safeWorker(innerCtx, log, q.Config.TableName, worker, *item)
		priority := priorityLabel(item.Priority)
		jobDurationSeconds.WithLabelValues(q.Config.TableName, priority).Observe(time.Since(workerStart).Seconds())
		if err != nil {
			log.Debug().Err(err).Msg("safeWorker failed")
		}

		// Update metrics
		if err == nil {
			processedQueueItems.WithLabelValues(q.Config.TableName, priority, mh.ResultSuccess).Inc()
		} else {
			processedQueueItems.WithLabelValues(q.Config.TableName, priority, mh.ResultFailure).Inc()
		}

		// Finalize the queue item (always use background context)
		q.dequeue(context.Background(), *item, err)

		// Continue quickly with next item
		delay = minLoopInterval
	}
	// Taken before each poll, so a wake-up during the poll is not lost.
	woken := q.waker.wait()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case <-woken:
			woken = q.waker.wait()
			poll()

		case <-time.After(delay):
			woken = q.waker.wait()
			poll()
		}
	}
}

// Keep collecting statistics until given context is canceled.
func (q *QueueHelper) collectStats(ctx context.Context, onStats StatsCallback) {
	// Start collecting stats quickly.
	delay := minLoopInterval

	for {
		select {
		case <-ctx.Done():
			return

		case <-time.After(delay):
			// Gather stats
			stats, err := q.getStats(ctx)
			if err == nil {
				// Update metrics
				waitingQueueItems.WithLabelValues(q.Config.TableName).Set(float64(stats.Waiting))
				waitingAndInProgressQueueItems.WithLabelValues(q.Config.TableName).
					Set(float64(stats.Waiting + stats.InProgress))
				totalQueueItems.WithLabelValues(q.Config.TableName).Set(float64(stats.Total))
				oldestWaitingQueueItemAge.WithLabelValues(q.Config.TableName).Set(stats.OldestWaitingAge())
				statsRequestsTotal.WithLabelValues(q.Config.TableName, mh.ResultSuccess).Inc()

				// Invoke callback if needed
				if onStats != nil {
					onStats(stats)
				}
			} else {
				// Error is already logged in getStats
				statsRequestsTotal.WithLabelValues(q.Config.TableName, mh.ResultFailure).Inc()
			}

			// Slow down to regular interval
			delay = q.Config.StatsInterval
		}
	}
}

// safeWorker wraps worker execution and recovers from panics.
func safeWorker(ctx context.Context, log zerolog.Logger, tableName string, worker func(context.Context, WorkItem) error, item WorkItem) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("worker panic: %v", r)
			workerPanicsTotal.WithLabelValues(tableName).Inc()
			log.Error().Err(err).Msg("Worker panic")
		}
	}()
	return worker(ctx, item)
}

// Keep collecting expired IN_PROGRESS items and finalize them.
func (q *QueueHelper) collectGarbage(ctx context.Context) {
	log := q.Dependencies.Log.With().
		Str("func", "collectGarbage").
		Logger()
	// Start collecting garbage quickly.
	delay := minLoopInterval

	for {
		select {
		case <-ctx.Done():
			return

		case <-time.After(delay):
			// Unless changes later, slow down to regular interval in next loop iteration
			delay = q.Config.GarbageCollectionInterval

			// Collect first
			foundAnItem, err := q.finalizeFirstExpiredInProgressItem(ctx)
			if err != nil {
				log.Debug().Err(err).Msg("finalizeFirstExpiredInProgressItem failed")
			} else if foundAnItem {
				log.Debug().Msg("Found a garbage item")
				foundGarbageItemsTotal.WithLabelValues(q.Config.TableName).Inc()
				delay = minLoopInterval
			}

			// Then drop abandoned items past their retention, a batch at a time
			more, err := q.deleteAbandonedItems(ctx)
			if err != nil {
				log.Warn().Err(err).Msg("deleting abandoned items failed")
			} else if more {
				delay = minLoopInterval
			}
		}
	}
}

// Finalize the first queue item that is IN_PROGRESS but has expired.
// An item that cannot be finalized is postponed, so it does not block the
// collection of the others.
// Returns: foundAnItem, error
func (q *QueueHelper) finalizeFirstExpiredInProgressItem(ctx context.Context) (bool, error) {
	log := q.Dependencies.Log.With().
		Str("func", "finalizeFirstExpiredInProgressItem").
		Logger()

	txCtx, cancel := context.WithTimeout(ctx, finalizeFirstExpiredInProgressItemTimeout)
	defer cancel()

	var found *queueItem
	now := time.Now().UTC()
	if err := q.transaction(txCtx, func(ctx context.Context, tx *gormio.DB) error {
		// Try to find first record with status IN_PROGRESS and long expired
		var item queueItem
		expiredThreshold := now.Add(-q.Config.ExpiredGracePeriod)
		if err := tx.
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Table(q.Config.TableName).
			Where("queue_status = ? AND expires_at IS NOT NULL AND expires_at < ?", stateInProgress, expiredThreshold).
			First(&item).Error; err != nil {
			if errors.Is(err, gormio.ErrRecordNotFound) {
				// Nothing, we're done
				return nil
			} else {
				// Query failed
				log.Warn().Err(err).Msg("query failed")
				return err
			}
		}
		// Found expired queue item
		found = &item
		if err := q.finalizeItem(ctx, item, q.expiredError(ErrLeaseExpired), now); err != nil {
			log.Warn().Err(err).Str("queue_id", item.ID).Msg("finalizing an expired item failed")
			return err
		}
		return nil
	}); err != nil {
		log.Debug().Err(err).Msg("finalizeFirstExpiredInProgressItem DB logic failed")
		if found != nil {
			if pErr := q.postponeCollection(ctx, *found, now); pErr != nil {
				log.Warn().Err(pErr).Str("queue_id", found.ID).Msg("postponing an expired item failed")
			}
		}
		return found != nil, err
	}
	return found != nil, nil
}

// postponeCollection makes an expired item that could not be finalized due
// for collection again after ExpiredRetryDelay (GarbageCollectionInterval when
// unset), so the collector reaches the next expired item meanwhile. It changes
// the item only if it is still that expired delivery.
func (q *QueueHelper) postponeCollection(ctx context.Context, item queueItem, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, extendLeaseTimeout)
	defer cancel()

	delay := q.Config.ExpiredRetryDelay
	if delay <= 0 {
		delay = q.Config.GarbageCollectionInterval
	}
	// The collector takes items that expired more than ExpiredGracePeriod ago.
	return q.getDB(ctx).
		Table(q.Config.TableName).
		Where("id = ? AND queue_status = ? AND attempts = ?", item.ID, stateInProgress, item.Attempts).
		Updates(map[string]any{
			"expires_at":       now.Add(delay - q.Config.ExpiredGracePeriod),
			"last_modified_at": now,
		}).Error
}

// dequeue updates or deletes queue item depending on worker result.
func (q *QueueHelper) dequeue(ctx context.Context, item WorkItem, err error) {
	log := q.Dependencies.Log.With().
		Str("func", "dequeue").
		Str("queue_id", item.ID).
		Str("record_id", item.RecordID).
		Logger()
	now := time.Now().UTC()

	expBackoff := backoff.NewExponentialBackOff()
	expBackoff.InitialInterval = backOffInitialInterval
	expBackoff.MaxInterval = backOffMaxInternal

	// Bound retries with context timeout
	retryCtx, cancel := context.WithTimeout(ctx, finalizeRetryTimeout)
	defer cancel()

	operation := func() (struct{}, error) {
		if dbErr := q.doFinalizeDelivery(retryCtx, item, err, now); dbErr != nil {
			log.Warn().Err(dbErr).Msg("retrying dequeue")
			return struct{}{}, dbErr
		}
		return struct{}{}, nil
	}

	_, retryErr := backoff.Retry(retryCtx, operation, backoff.WithBackOff(expBackoff))
	if retryErr != nil {
		log.Error().Err(retryErr).Msg("dequeue failed after retries")
	}
}

// doFinalizeDelivery finalizes a worker's result if its delivery still decides
// what happens to the item. The row is locked from the check to the change, so
// neither the collector nor another worker can move the item in between.
//
// The result is dropped with a warning when:
//   - the item is gone: another delivery finished it;
//   - the item is IN_PROGRESS with a later attempt: another worker runs it now;
//   - the delivery failed, but its attempt was already finalized (the collector
//     or Reclaim requeued or abandoned it): counting the failure again would use
//     up an attempt that never ran.
//
// A success still deletes a requeued or abandoned item, as before: the work is
// done, so the pending retry is not needed.
func (q *QueueHelper) doFinalizeDelivery(ctx context.Context, delivery WorkItem, err error, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, doFinalizeTimeout)
	defer cancel()

	log := q.Dependencies.Log.With().Str("queue_id", delivery.ID).Int("attempt", delivery.Attempts).Logger()
	return q.transaction(ctx, func(ctx context.Context, tx *gormio.DB) error {
		var current queueItem
		dbErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Table(q.Config.TableName).
			First(&current, "id = ?", delivery.ID).Error
		if errors.Is(dbErr, gormio.ErrRecordNotFound) {
			log.Warn().Msg("dropping a result for an item that no longer exists")
			return nil
		}
		if dbErr != nil {
			return dbErr
		}
		// Every way an attempt is finalized either counts it (attempts moves on)
		// or abandons the item.
		laterAttempt := current.Attempts != delivery.Attempts-1
		switch {
		case current.QueueStatus == stateInProgress && laterAttempt:
			log.Warn().Msg("dropping a result for an item another worker holds now")
			return nil
		case err != nil && (laterAttempt || current.QueueStatus == stateAbandoned):
			log.Warn().Str("status", string(current.QueueStatus)).
				Msg("dropping a failure for an attempt that was already finalized")
			return nil
		}
		return q.finalizeItem(ctx, current, err, now)
	})
}

// finalizeItem abandons, requeues or deletes item, which the caller has loaded.
// Note: Given context MUST have a timeout.
func (q *QueueHelper) finalizeItem(ctx context.Context, item queueItem, err error, now time.Time) error {
	if err != nil {
		// item.Attempts counts the failed attempts before this one.
		if item.Attempts+1 >= q.Config.MaxAttempts || IsPermanent(err) {
			// Abandon item permanently
			return q.setWorkerItemAbandoned(ctx, item, now, abandonCause(err))
		}
		// Requeue item for retry with backoff delay
		return q.requeueWorkerItem(ctx, item, now, err)
	}
	// Delete successfully processed item
	return q.deleteWorkerItem(ctx, item)
}

// setWorkerItemAbandoned marks an item as abandoned.
// Invokes OnAbandon and OnAbandonTx, and registers OnAbandoned to run after the
// commit, if defined.
// Note: Given context MUST have a timeout.
func (q *QueueHelper) setWorkerItemAbandoned(ctx context.Context, item queueItem, now time.Time, cause error) error {
	// Check deadline
	if _, ok := ctx.Deadline(); !ok {
		return fmt.Errorf("context has no deadline")
	}
	// Attempts is numbered the same way it is at pickup: the attempts column
	// counts *completed* failed attempts, so the one that has just failed -- the
	// one being given up on -- is item.Attempts + 1.
	abandoned := WorkItem{ID: item.ID, RecordID: item.RecordID, Attempts: item.Attempts + 1, Priority: item.Priority}
	if q.Dependencies.OnAbandon != nil {
		q.Dependencies.OnAbandon(abandoned)
	}
	db := q.getDB(ctx)
	if err := db.Table(q.Config.TableName).
		Where("id = ?", item.ID).
		Updates(map[string]any{
			"queue_status":     stateAbandoned,
			"last_modified_at": now.UTC(),
		}).Error; err != nil {
		return err
	}
	if q.Dependencies.OnAbandonTx != nil {
		if err := q.Dependencies.OnAbandonTx(ctx, db, abandoned, cause); err != nil {
			return fmt.Errorf("OnAbandonTx: %w", err)
		}
	}
	if q.Dependencies.OnAbandoned != nil {
		afterCommit(ctx, func(ctx context.Context) { q.Dependencies.OnAbandoned(ctx, abandoned, cause) })
	}
	return nil
}

// requeueWorkerItem reschedules a failed item with exponential backoff delay.
// Attempts are incremented, max delay capped at 1 hour.
// Note: Given context MUST have a timeout.
func (q *QueueHelper) requeueWorkerItem(ctx context.Context, item queueItem, now time.Time, err error) error {
	// Check deadline
	if _, ok := ctx.Deadline(); !ok {
		return fmt.Errorf("context has no deadline")
	}

	// Calculate backoff time
	var backoffTime time.Duration

	if ok, delay := IsRetryAfter(err); ok {
		backoffTime = delay
	} else {
		// Exponential backoff: double delay each attempt, max 1 hour.
		backoffTime = time.Duration(1<<item.Attempts) * time.Minute
		if backoffTime > time.Hour {
			backoffTime = time.Hour
		}
	}

	notBefore := now.Add(backoffTime).UTC()
	db := q.getDB(ctx)
	if err := db.Table(q.Config.TableName).
		Where("id = ?", item.ID).
		Updates(map[string]any{
			"queue_status":          stateQueued,
			"do_not_execute_before": notBefore,
			"last_modified_at":      now.UTC(),
			"attempts":              gormio.Expr("attempts + 1"),
		}).Error; err != nil {
		return err
	}
	return q.notifyIfRunnable(db, &notBefore, now)
}

// deleteWorkerItem delete the worker item
// Note: Given context MUST have a timeout.
func (q *QueueHelper) deleteWorkerItem(ctx context.Context, item queueItem) error {
	// Check deadline
	if _, ok := ctx.Deadline(); !ok {
		return fmt.Errorf("context has no deadline")
	}

	return q.getDB(ctx).
		Table(q.Config.TableName).
		Where("id = ?", item.ID).
		Delete(&queueItem{}).Error
}
