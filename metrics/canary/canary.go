package canary

import "github.com/duongcongtoai/helper/metrics"

const (
	// TestResultSuccess is the label for a successful test.
	// Deprecated: use metrics.ResultSuccess instead
	TestResultSuccess = metrics.ResultSuccess
	// TestResultFailure is the label for a failed test.
	// Deprecated: use metrics.ResultFailure instead
	TestResultFailure = metrics.ResultFailure
)

var (
	// Namespace for canary metrics
	namespace = metrics.Namespace("helper_canary")
	// Component name for metrics
	component = namespace.Component("tests")
	// canaryTestCounters holds the number of times the canary test has been run.
	// With the given test and the given result.
	// Labels [service, test, result]
	canaryTestCounters = metrics.MustRegisterCounterVec(
		component.Name("processed"),
		"Total number of canary tests",
		"service", "test", "result",
	)
)

// IncrementCanaryTestCounters increments the canary test counters for the given service and test.
func IncrementCanaryTestCounters(service, test string, success bool) {
	if success {
		// increase success and leave failure at the current value
		// this is done to ensure both success and failure metrics are published for new pods
		canaryTestCounters.WithLabelValues(service, test, metrics.ResultFailure)
		canaryTestCounters.WithLabelValues(service, test, metrics.ResultSuccess).Inc()
	} else {
		// increase failure and leave success at the current value
		// this is done to ensure both success and failure metrics are published for new pods
		canaryTestCounters.WithLabelValues(service, test, metrics.ResultFailure).Inc()
		canaryTestCounters.WithLabelValues(service, test, metrics.ResultSuccess)
	}
}
