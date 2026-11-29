package service

import (
	"errors"
	"strconv"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/metrics"
)

// The reason label values of keyloop_scheduler_appointments_total form a closed
// classification of the error CreateAppointment returns, derived from the model
// sentinels with errors.Is, so no free text or wrapped message ever reaches a
// label.

const (
	// reasonSuccess is the reason label for a nil error.
	reasonSuccess = "success"

	// reasonInvalidInput is the reason label for model.ErrInvalidInput.
	reasonInvalidInput = "invalid_input"

	// reasonConflict is the reason label for model.ErrConflict.
	reasonConflict = "conflict"

	// reasonNotFound is the reason label for model.ErrNotFound.
	reasonNotFound = "not_found"

	// reasonNoEligibleTechnician is the reason label for
	// model.ErrNoEligibleTechnician.
	reasonNoEligibleTechnician = "no_eligible_technician"

	// reasonNoEligibleBay is the reason label for model.ErrNoEligibleBay.
	reasonNoEligibleBay = "no_eligible_bay"

	// reasonOutsideOperatingHours is the reason label for
	// model.ErrOutsideOperatingHours.
	reasonOutsideOperatingHours = "outside_operating_hours"

	// reasonVehicleCustomerMismatch is the reason label for
	// model.ErrVehicleCustomerMismatch.
	reasonVehicleCustomerMismatch = "vehicle_customer_mismatch"

	// reasonInternal is the reason label for an error that matches no sentinel,
	// so an unclassified failure stays visible instead of disappearing.
	reasonInternal = "internal"
)

// The lookup label values of
// keyloop_scheduler_allocation_search_duration_seconds name which eligibility
// query an observation belongs to.

const (
	// lookupTechnician is the lookup label for a FindEligibleTechnicians call.
	lookupTechnician = "technician"

	// lookupBay is the lookup label for a FindEligibleServiceBays call.
	lookupBay = "bay"
)

// The domain metrics of the booking service. Registration lives in one var
// block so the exported scheduler metric set is visible in one place. The
// families are keyloop_scheduler_appointments_total,
// keyloop_scheduler_availability_checks_total,
// keyloop_scheduler_cancellations_total, and
// keyloop_scheduler_allocation_search_duration_seconds.
var (
	// schedulerName is the shared keyloop_scheduler prefix of the families below.
	schedulerName = metrics.Namespace("keyloop").Component("scheduler")

	// appointmentsTotal counts appointment creation attempts by result and the
	// classified failure reason.
	appointmentsTotal = metrics.MustRegisterCounterVec(
		schedulerName.Name("appointments_total"),
		"Total number of appointment creation attempts by result and reason.",
		"result", "reason",
	)

	// availabilityChecksTotal counts availability decisions. A failed check
	// counts as not available, so one call always yields exactly one increment.
	availabilityChecksTotal = metrics.MustRegisterCounterVec(
		schedulerName.Name("availability_checks_total"),
		"Total number of availability checks by whether the slot was available.",
		"available",
	)

	// cancellationsTotal counts cancellation attempts by result.
	cancellationsTotal = metrics.MustRegisterCounterVec(
		schedulerName.Name("cancellations_total"),
		"Total number of appointment cancellation attempts by result.",
		"result",
	)

	// allocationSearchDuration observes how long the eligibility lookups take.
	// It uses prometheus.DefBuckets, which patterns.md prescribes; custom
	// buckets would need prometheus.NewHistogramVec directly.
	allocationSearchDuration = metrics.MustRegisterHistogramVec(
		schedulerName.Name("allocation_search_duration_seconds"),
		"Histogram of eligibility lookup latencies in seconds by resource kind.",
		"lookup",
	)
)

// resultLabel maps an error onto the shared result label values: a nil error is
// metrics.ResultSuccess, everything else is metrics.ResultFailure.
func resultLabel(err error) string {
	if err != nil {
		return metrics.ResultFailure
	}
	return metrics.ResultSuccess
}

// appointmentReason classifies the error CreateAppointment returned into one
// fixed label value. Matching runs on errors.Is, so a wrapped sentinel is
// classified like the sentinel itself and the wrapped text never reaches the
// label. An unclassifiable error is "internal" rather than dropped, so failures
// stay visible.
func appointmentReason(err error) string {
	switch {
	case err == nil:
		return reasonSuccess
	case errors.Is(err, model.ErrInvalidInput):
		return reasonInvalidInput
	case errors.Is(err, model.ErrConflict):
		return reasonConflict
	case errors.Is(err, model.ErrNotFound):
		return reasonNotFound
	case errors.Is(err, model.ErrNoEligibleTechnician):
		return reasonNoEligibleTechnician
	case errors.Is(err, model.ErrNoEligibleBay):
		return reasonNoEligibleBay
	case errors.Is(err, model.ErrOutsideOperatingHours):
		return reasonOutsideOperatingHours
	case errors.Is(err, model.ErrOperatingHoursViolation):
		return reasonOutsideOperatingHours
	case errors.Is(err, model.ErrVehicleCustomerMismatch):
		return reasonVehicleCustomerMismatch
	default:
		return reasonInternal
	}
}

// boolLabel renders a boolean decision as the low-cardinality label values
// "true" and "false".
func boolLabel(v bool) string {
	return strconv.FormatBool(v)
}
