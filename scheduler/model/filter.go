package model

import (
	"github.com/google/uuid"
)

// AppointmentFilter selects appointments for a list operation. A nil pointer
// or an empty string means the criterion is not applied.
//
// It lives in the domain rather than in service because it is a query value
// object with no transport concerns: the GORM repository consumes it and the
// service port only forwards it.
type AppointmentFilter struct {
	// CustomerID filters appointments by customer ID.
	CustomerID *uuid.UUID
	// DealershipID filters appointments by dealership ID.
	DealershipID *uuid.UUID
	// Status filters appointments by status.
	Status string
}
