package model

import (
	"errors"
)

// ErrNotFound is returned when a requested entity does not exist.
var ErrNotFound = errors.New("entity not found")

// ErrConflict is returned when there is a scheduling or resource allocation conflict.
var ErrConflict = errors.New("scheduling conflict")

// ErrInvalidInput is returned when input data validation fails.
var ErrInvalidInput = errors.New("invalid input")

// ErrVehicleCustomerMismatch is returned when the vehicle does not belong to the specified customer.
var ErrVehicleCustomerMismatch = errors.New("vehicle does not belong to customer")

// ErrOutsideOperatingHours is returned when the requested time interval is outside dealership operating hours.
var ErrOutsideOperatingHours = errors.New("requested time is outside dealership operating hours")

// ErrNoEligibleTechnician is returned when no qualified and available technician is found.
var ErrNoEligibleTechnician = errors.New("no eligible technician available")

// ErrNoEligibleBay is returned when no compatible and available service bay is found.
var ErrNoEligibleBay = errors.New("no eligible service bay available")

// ErrOperatingHoursViolation is returned when an appointment requested time violates dealership operating hours.
var ErrOperatingHoursViolation = errors.New("appointment time violates operating hours")
