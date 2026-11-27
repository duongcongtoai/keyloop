package queue

import "time"

// QueueStatus is possible statuses for a queue
type status string

const (
	// status where nothing is worked on that node of queue
	stateQueued status = "QUEUED"
	// status when node is being worked upon
	stateInProgress status = "IN_PROGRESS"
	// status when max retry are done, so we will put node to abandoned state
	stateAbandoned status = "ABANDONED"
)

const (
	// defaultMaxAttempts is how many attempts an item gets when
	// Config.MaxAttempts is unset: the first attempt and ten retries.
	defaultMaxAttempts = 11
	// default queue item expiration
	defaultQueueItemExpiration = time.Hour
	// Default MaxWorkerDuration value
	defaultMaxWorkerDuration = time.Minute * 30
	// backOffInitialInterval is the starting delay between retries during finalization.
	backOffInitialInterval = 200 * time.Millisecond
	// backOffMaxInternal is the maximum delay allowed between retries.
	backOffMaxInternal = 5 * time.Second
	// finalizeRetryTimeout is the total time window allowed for retrying finalization.
	finalizeRetryTimeout = 30 * time.Second
	// Minimum interval between polling for new queue items
	minLoopInterval = 50 * time.Millisecond
	// Maximum interval between polling for new queue items
	maxLoopInterval = 30 * time.Second
	// Default interval between polling for queue statistics
	statsInterval = 30 * time.Second
	// Interval between polling for garbage items
	garbageCollectionInterval = time.Minute * 5
	// How long past its expiry an IN_PROGRESS item is left alone by default
	defaultExpiredGracePeriod = time.Hour
)

// queueItem represents the queue structure
type queueItem struct {
	// unique identifier of queue
	ID string `gorm:"column:id;primaryKey"`
	// Identifier of the entity queue is going to process.
	RecordID string
	// state of queue, default is queued
	QueueStatus status
	// Priority of this item; higher numbers mean higher priority
	Priority int16
	// number of attempt to retry particular node
	Attempts int
	// time before which queue shouldn't be executed
	DoNotExecuteBefore *time.Time
	// created time of queue
	CreatedAt time.Time `gorm:"column:created_at;autoCreateTime"`
	// updated time of queue
	LastModifiedAt time.Time `gorm:"column:last_modified_at;autoUpdateTime"`
	// time at which execution of node started
	StartedAt *time.Time
	// maximum time till which node will execute, if not will moved back of the queue by garbage collector
	// by default StartedAt + 1 hour
	ExpiresAt *time.Time
}

// WorkItem payload exposed to workers
type WorkItem struct {
	// unique identifier of queue
	ID string
	// Identifier of the entity queue is going to process.
	RecordID string
	// Attempts is which attempt this delivery is, counting from 1. A worker uses
	// it to report retry pressure and to record the attempt a result belongs to.
	Attempts int
	// Priority is the item's priority, as given to Enqueue (WithPriority).
	Priority int16
}
