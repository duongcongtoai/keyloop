package queue

import (
	"strconv"

	mh "github.com/duongcongtoai/helper/metrics"
	"github.com/prometheus/client_golang/prometheus"
)

// jobDurationBuckets covers sub-second to 2-hour durations for queue wait and processing time.
var jobDurationBuckets = []float64{0.1, 0.5, 1, 5, 10, 30, 60, 300, 900, 1800, 3600, 7200}

const (
	metricNamespace = "helper_queue"
	metricComponent = "helper"
)

var (
	ns   = mh.Namespace(metricNamespace)
	comp = ns.Component(metricComponent)

	processedQueueItems            = mh.MustRegisterCounterVec(comp.Name("processed_queue_items"), "Number of queue items that have been processed", "table_name", "priority", "result")
	waitingQueueItems              = mh.MustRegisterGaugeVec(comp.Name("waiting_queue_items"), "Number of queue items waiting to be processed", "table_name")
	waitingAndInProgressQueueItems = mh.MustRegisterGaugeVec(comp.Name("waiting_and_in_progress_queue_items"), "Number of queue items in progress and waiting to be processed", "table_name")
	totalQueueItems                = mh.MustRegisterGaugeVec(comp.Name("total_queue_items"), "Total number of items in queue", "table_name")
	// Depth says how much work there is; age says whether it is moving. A depth
	// of 40 with an oldest of three minutes is a busy queue, a depth of 3 with an
	// oldest of six hours is a stuck one, and no counter can tell them apart.
	oldestWaitingQueueItemAge  = mh.MustRegisterGaugeVec(comp.Name("oldest_waiting_queue_item_age_seconds"), "Age in seconds of the oldest item still waiting to be executed, or 0 when none is waiting", "table_name")
	statsRequestsTotal         = mh.MustRegisterCounterVec(comp.Name("stats_requests_total"), "Number of statistics requests by result", "table_name", "result")
	workerPanicsTotal          = mh.MustRegisterCounterVec(comp.Name("worker_panics_total"), "Number of panics in queue workers", "table_name")
	foundGarbageItemsTotal     = mh.MustRegisterCounterVec(comp.Name("found_garbage_items_total"), "Number of garbage queue items that was found", "table_name")
	deletedAbandonedItemsTotal = mh.MustRegisterCounterVec(comp.Name("deleted_abandoned_items_total"), "Number of ABANDONED queue items deleted after their retention", "table_name")

	// Latency
	jobQueueWaitTimeSeconds = mustNewHistogramVec("job_queue_wait_time_seconds",
		"Time a job spent waiting in the queue before being picked up for processing", jobDurationBuckets, "table_name", "priority")
	jobDurationSeconds = mustNewHistogramVec("job_duration_seconds",
		"Time a worker spent processing a job, excluding queue wait time", jobDurationBuckets, "table_name", "priority")

	// Cumulative flow diagram counters
	enqueuedQueueItemsTotal = mh.MustRegisterCounterVec(comp.Name("enqueued_queue_items_total"), "Number of new queue items added to the queue", "table_name", "priority")
	startedQueueItemsTotal  = mh.MustRegisterCounterVec(comp.Name("started_queue_items_total"), "Number of queue items picked up for processing", "table_name", "priority")
)

// priorityLabel is the "priority" label value of an item's priority. The
// per-item series carry it so a caller that queues items of different kinds
// at different priorities can tell them apart; the gauges stay per table.
func priorityLabel(priority int16) string {
	return strconv.Itoa(int(priority))
}

// mustNewHistogramVec registers a HistogramVec with custom buckets.
// mh.MustRegisterHistogramVec does not expose bucket configuration, so we use prometheus directly here.
func mustNewHistogramVec(name, help string, buckets []float64, labelNames ...string) *prometheus.HistogramVec {
	h := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: metricNamespace,
		Subsystem: metricComponent,
		Name:      name,
		Help:      help,
		Buckets:   buckets,
	}, labelNames)
	prometheus.MustRegister(h)
	return h
}
