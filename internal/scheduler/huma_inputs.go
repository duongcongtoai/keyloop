package scheduler

import (
	"fmt"
	"time"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/internal/scheduler/service"
	"github.com/google/uuid"
)

// createAppointmentInput is the Huma input wrapper for POST /appointments. The
// Body field's type is the request contract: service.CreateAppointmentRequest
// stays in scheduler/service and carries the json tags that define the wire
// shape; this wrapper only adapts it to Huma's typed input.
type createAppointmentInput struct {
	// Body is the JSON request body decoded and validated by Huma before the
	// handler runs.
	Body service.CreateAppointmentRequest
}

// createAppointmentOutput is the Huma output wrapper for POST /appointments.
// Huma serialises Body as service.AppointmentResponse and answers with the
// operation's DefaultStatus (201 Created) when the handler returns no error.
type createAppointmentOutput struct {
	// Body is the JSON response body served on successful creation.
	Body service.AppointmentResponse
}

// appointmentIDInput is the Huma input wrapper for every route addressed by a
// single appointment: GET /appointments/{id} and both cancel verbs. uuid.UUID
// implements encoding.TextUnmarshaler, so Huma parses the {id} segment itself
// and answers a malformed value with a 400 problem+json before the handler
// runs; no manual uuid.Parse is needed in the handlers.
type appointmentIDInput struct {
	// ID is the appointment identifier taken from the path.
	ID uuid.UUID `path:"id" format:"uuid" doc:"Identifier of the appointment"`
}

// listAppointmentsInput is the Huma input wrapper for GET /appointments. Every
// filter is optional. The UUID filters are declared as strings rather than
// uuid.UUID or *uuid.UUID: Huma panics on pointer parameters, and a value-type
// uuid.UUID cannot distinguish an absent parameter from an explicit
// all-zeros UUID, which would silently turn the list into an empty result.
// format:"uuid" keeps wire-syntax validation in Huma, so a malformed value is
// a 400 problem+json; parseOptionalUUID re-checks it defensively.
type listAppointmentsInput struct {
	// CustomerID optionally restricts the list to one customer.
	CustomerID string `query:"customerId" format:"uuid" required:"false" doc:"Filter by customer UUID"`
	// DealershipID optionally restricts the list to one dealership.
	DealershipID string `query:"dealershipId" format:"uuid" required:"false" doc:"Filter by dealership UUID"`
	// Status optionally restricts the list to one appointment status.
	Status string `query:"status" required:"false" doc:"Filter by appointment status"`
}

// availabilityInput is the Huma input wrapper for GET /availability. Every
// parameter is required, which Huma only enforces when the field is tagged
// required:"true": query parameters are optional by default even for
// non-pointer types. Huma rejects a missing or malformed value with a 400
// problem+json, matching the contract the plain handler previously served.
type availabilityInput struct {
	// DealershipID is the target dealership.
	DealershipID uuid.UUID `query:"dealershipId" format:"uuid" required:"true" doc:"Target dealership UUID"`
	// ServiceTypeID is the requested service type.
	ServiceTypeID uuid.UUID `query:"serviceTypeId" format:"uuid" required:"true" doc:"Requested service type UUID"`
	// StartTime is the desired slot start, an RFC 3339 timestamp.
	StartTime time.Time `query:"startTime" required:"true" doc:"Slot start time (RFC3339)"`
}

// appointmentOutput is the Huma output wrapper for the single-resource
// appointment responses: GET /appointments/{id}.
type appointmentOutput struct {
	// Body is the appointment served on success.
	Body service.AppointmentResponse
}

// appointmentListOutput is the Huma output wrapper for GET /appointments.
// service.Booking always returns a non-nil slice, so an empty result is
// serialised as [] and never as null.
type appointmentListOutput struct {
	// Body is the filtered list of appointments.
	Body []service.AppointmentResponse
}

// cancelAppointmentOutput is the Huma output wrapper for the cancel routes. It
// deliberately has no Body field, so Huma writes the operation's
// DefaultStatus (204 No Content) with an empty response body.
type cancelAppointmentOutput struct{}

// availabilityOutput is the Huma output wrapper for GET /availability.
type availabilityOutput struct {
	// Body is the availability result for the requested slot.
	Body service.AvailabilityResponse
}

// dealershipListOutput is the Huma output wrapper for GET /dealerships. The
// service returns a non-nil slice, so an empty list serialises as [].
type dealershipListOutput struct {
	// Body is every dealership.
	Body []service.DealershipResponse
}

// serviceTypeListOutput is the Huma output wrapper for GET /service-types. The
// service returns a non-nil slice, so an empty list serialises as [].
type serviceTypeListOutput struct {
	// Body is every service type.
	Body []service.ServiceTypeResponse
}

// parseOptionalUUID converts an absent or empty query parameter into a nil
// filter and a non-empty one into a UUID pointer. A malformed value is reported
// as model.ErrInvalidInput so mapError turns it into a 400; Huma's
// format:"uuid" validation normally rejects it earlier, which keeps this a
// defensive second line.
func parseOptionalUUID(value, name string) (*uuid.UUID, error) {
	if value == "" {
		return nil, nil
	}
	id, err := uuid.Parse(value)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid %s parameter", model.ErrInvalidInput, name)
	}
	return &id, nil
}

// newAppointmentFilter builds the domain filter from the validated query
// parameters of GET /appointments. An empty status leaves the criterion
// unapplied, matching the previous handler.
func newAppointmentFilter(in *listAppointmentsInput) (model.AppointmentFilter, error) {
	customerID, err := parseOptionalUUID(in.CustomerID, "customerId")
	if err != nil {
		return model.AppointmentFilter{}, err
	}
	dealershipID, err := parseOptionalUUID(in.DealershipID, "dealershipId")
	if err != nil {
		return model.AppointmentFilter{}, err
	}
	return model.AppointmentFilter{
		CustomerID:   customerID,
		DealershipID: dealershipID,
		Status:       in.Status,
	}, nil
}
