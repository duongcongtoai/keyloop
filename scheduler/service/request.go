package service

import (
	"time"

	"github.com/google/uuid"
)

// CreateAppointmentRequest is the input for booking an appointment. It is
// decoded from the POST /appointments JSON body.
type CreateAppointmentRequest struct {
	// CustomerID is the identifier of the customer requesting the service.
	CustomerID uuid.UUID `json:"customerId"`
	// VehicleID is the identifier of the customer's vehicle.
	VehicleID uuid.UUID `json:"vehicleId"`
	// DealershipID is the identifier of the target dealership.
	DealershipID uuid.UUID `json:"dealershipId"`
	// ServiceTypeID is the identifier of the requested service type.
	ServiceTypeID uuid.UUID `json:"serviceTypeId"`
	// StartTime is the requested start timestamp.
	StartTime time.Time `json:"startTime"`
}

// CheckAvailabilityRequest is the input for an availability query. The HTTP
// handler parses and validates the GET /availability query parameters before
// building it.
type CheckAvailabilityRequest struct {
	// DealershipID is the target dealership identifier.
	DealershipID uuid.UUID `json:"dealershipId"`
	// ServiceTypeID is the service type identifier.
	ServiceTypeID uuid.UUID `json:"serviceTypeId"`
	// StartTime is the desired start time.
	StartTime time.Time `json:"startTime"`
}

// AppointmentFilter selects appointments for a list operation. A nil pointer
// or an empty string means the criterion is not applied.
type AppointmentFilter struct {
	// CustomerID filters appointments by customer ID.
	CustomerID *uuid.UUID
	// DealershipID filters appointments by dealership ID.
	DealershipID *uuid.UUID
	// Status filters appointments by status.
	Status string
}
