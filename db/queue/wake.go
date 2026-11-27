package queue

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	gormio "gorm.io/gorm"
)

const (
	// PostgreSQL's limit for identifiers, and so for channel names
	maxChannelNameLength = 63
	// How long the listener waits for a notification before it replaces its
	// connection, so a connection that died silently is noticed. Until then
	// the workers' fallback poll covers.
	listenWait = 5 * time.Minute
	// Bounds of the delay before the listener retries after a failure
	listenRetryMin = time.Second
	listenRetryMax = 30 * time.Second
)

// waker wakes every idle processing loop at once. Its zero value is ready.
type waker struct {
	mu sync.Mutex
	ch chan struct{}
}

// wait returns a channel that is closed by the next wake.
func (w *waker) wait() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ch == nil {
		w.ch = make(chan struct{})
	}
	return w.ch
}

// wake closes the channel every loop waits on, and starts a new one.
func (w *waker) wake() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ch != nil {
		close(w.ch)
	}
	w.ch = make(chan struct{})
}

// notifyIfRunnable sends a notification on the table's channel when
// WakeOnEnqueue is set and an item that runs at notBefore can run now. It
// belongs in the transaction that writes the item: PostgreSQL delivers it on
// commit and drops it on rollback.
func (q *QueueHelper) notifyIfRunnable(tx *gormio.DB, notBefore *time.Time, now time.Time) error {
	if !q.Config.WakeOnEnqueue || (notBefore != nil && notBefore.After(now)) {
		return nil
	}
	return tx.Exec("SELECT pg_notify(?, '')", q.Config.TableName).Error
}

// listen wakes the processing loops whenever an item is enqueued, until ctx
// ends. It holds one connection from the pool. After every LISTEN it wakes the
// loops once, for items enqueued while it was not listening.
func (q *QueueHelper) listen(ctx context.Context) {
	log := q.Dependencies.Log.With().Str("func", "listen").Str("table", q.Config.TableName).Logger()
	retry := listenRetryMin
	for ctx.Err() == nil {
		err := q.listenOnce(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, errListenUnsupported):
			log.Warn().Err(err).Msg("not listening; idle workers poll instead")
			return
		case err == nil:
			// The wait ended without a failure: start over at once.
			retry = listenRetryMin
			continue
		}
		log.Warn().Err(err).Dur("retry_in", retry).Msg("listening failed; idle workers poll meanwhile")
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
		retry = min(2*retry, listenRetryMax)
	}
}

var (
	errListenUnsupported = errors.New("the database driver is not pgx")
	// A wait ended without a notification. Wraps driver.ErrBadConn so the pool
	// drops the connection.
	errWaitEnded = fmt.Errorf("no notification within %s: %w", listenWait, driver.ErrBadConn)
)

// listenOnce takes a connection, listens until a wait ends without a
// notification or fails, and discards the connection. It returns nil when the
// wait ended normally.
func (q *QueueHelper) listenOnce(ctx context.Context) error {
	sqlDB, err := q.Dependencies.DB.DB()
	if err != nil {
		return err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	err = conn.Raw(func(driverConn any) error {
		c, ok := driverConn.(*stdlib.Conn)
		if !ok {
			return errListenUnsupported
		}
		pc := c.Conn()
		if _, err := pc.Exec(ctx, "LISTEN "+pgx.Identifier{q.Config.TableName}.Sanitize()); err != nil {
			return fmt.Errorf("LISTEN: %w (%w)", err, driver.ErrBadConn)
		}
		q.waker.wake()
		for {
			waitCtx, cancel := context.WithTimeout(ctx, listenWait)
			_, err := pc.WaitForNotification(waitCtx)
			cancel()
			if err != nil {
				// The connection is in an unknown state after an interrupted
				// wait: drop it from the pool and start over on a new one.
				if ctx.Err() == nil && waitCtx.Err() != nil {
					return errWaitEnded
				}
				return fmt.Errorf("waiting for a notification: %w (%w)", err, driver.ErrBadConn)
			}
			q.waker.wake()
		}
	})
	if errors.Is(err, errWaitEnded) {
		return nil
	}
	return err
}
