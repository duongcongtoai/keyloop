package service

import (
	"time"

	"github.com/google/uuid"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
)

// AppointmentResources holds allocated resource IDs for an appointment. A
// uuid.Nil technician or service bay serialises as
// "00000000-0000-0000-0000-000000000000": the fields deliberately carry no
// omitempty tag to preserve the wire contract.
type AppointmentResources struct {
	// TechnicianID is the allocated technician resource ID.
	TechnicianID uuid.UUID `json:"technicianId"`
	// ServiceBayID is the allocated service bay resource ID.
	ServiceBayID uuid.UUID `json:"serviceBayId"`
}

// AppointmentResponse is the response structure for appointment details.
type AppointmentResponse struct {
	// ID is the unique identifier of the appointment.
	ID uuid.UUID `json:"id"`
	// Status is the current status of the appointment.
	Status string `json:"status"`
	// CustomerID is the customer identifier.
	CustomerID uuid.UUID `json:"customerId"`
	// VehicleID is the vehicle identifier.
	VehicleID uuid.UUID `json:"vehicleId"`
	// DealershipID is the dealership identifier.
	DealershipID uuid.UUID `json:"dealershipId"`
	// ServiceTypeID is the service type identifier.
	ServiceTypeID uuid.UUID `json:"serviceTypeId"`
	// StartTime is the appointment start time.
	StartTime time.Time `json:"startTime"`
	// EndTime is the appointment end time.
	EndTime time.Time `json:"endTime"`
	// DurationMinutes is the duration in minutes.
	DurationMinutes int `json:"durationMinutes"`
	// Resources holds allocated resources.
	Resources AppointmentResources `json:"resources"`
	// CreatedAt is the creation timestamp.
	CreatedAt time.Time `json:"createdAt"`
}

// AvailabilityResponse is the response structure for availability checks.
type AvailabilityResponse struct {
	// Available indicates whether resources are available for booking.
	Available bool `json:"available"`
	// DealershipID is the dealership identifier.
	DealershipID uuid.UUID `json:"dealershipId"`
	// ServiceTypeID is the service type identifier.
	ServiceTypeID uuid.UUID `json:"serviceTypeId"`
	// StartTime is the start time.
	StartTime time.Time `json:"startTime"`
	// EndTime is the end time.
	EndTime time.Time `json:"endTime"`
	// DurationMinutes is the duration in minutes.
	DurationMinutes int `json:"durationMinutes"`
	// CandidateTechnicians lists eligible and available technician IDs.
	CandidateTechnicians []uuid.UUID `json:"candidateTechnicians"`
	// CandidateServiceBays lists eligible and available service bay IDs.
	CandidateServiceBays []uuid.UUID `json:"candidateServiceBays"`
	// Reason provides explanation if resources are unavailable.
	Reason string `json:"reason,omitempty"`
}

// DealershipResponse is the response structure for a dealership.
type DealershipResponse struct {
	// ID is the unique identifier of the dealership.
	ID uuid.UUID `json:"id"`
	// Name is the name of the dealership.
	Name string `json:"name"`
	// Timezone is the IANA timezone identifier of the dealership.
	Timezone string `json:"timezone"`
}

// ServiceTypeResponse is the response structure for a service type.
type ServiceTypeResponse struct {
	// ID is the unique identifier of the service type.
	ID uuid.UUID `json:"id"`
	// Name is the name of the service type.
	Name string `json:"name"`
	// DurationMinutes is the fixed duration of the service in minutes.
	DurationMinutes int `json:"durationMinutes"`
}

// newAppointmentResponse maps an appointment entity and its allocated
// resource IDs onto the response value. Every field is copied by name; no
// model type is embedded or aliased.
func newAppointmentResponse(a model.Appointment, techID, bayID uuid.UUID) AppointmentResponse {
	return AppointmentResponse{
		ID:              a.ID,
		Status:          a.Status,
		CustomerID:      a.CustomerID,
		VehicleID:       a.VehicleID,
		DealershipID:    a.DealershipID,
		ServiceTypeID:   a.ServiceTypeID,
		StartTime:       a.StartTime,
		EndTime:         a.EndTime,
		DurationMinutes: a.DurationMinutes,
		Resources: AppointmentResources{
			TechnicianID: techID,
			ServiceBayID: bayID,
		},
		CreatedAt: a.CreatedAt,
	}
}

// newAppointmentResponses groups allocations by appointment and maps every
// appointment onto a response value. It always returns a non-nil slice so an
// empty result encodes as "[]" instead of "null".
func newAppointmentResponses(appointments []model.Appointment, allocations []model.ResourceAllocation) ([]AppointmentResponse, error) {
	allocsByAppt := make(map[uuid.UUID][]model.ResourceAllocation)
	for _, alloc := range allocations {
		allocsByAppt[alloc.AppointmentID] = append(allocsByAppt[alloc.AppointmentID], alloc)
	}

	responses := make([]AppointmentResponse, 0, len(appointments))
	for _, appt := range appointments {
		technicianID, serviceBayID, err := resourcesFromAllocations(appt.ID, allocsByAppt[appt.ID])
		if err != nil {
			return nil, err
		}
		responses = append(responses, newAppointmentResponse(appt, technicianID, serviceBayID))
	}

	return responses, nil
}

// newAvailabilityResponse builds an availability response from the checked
// inputs and the resources found for the window. Reason keeps its omitempty
// tag, so an empty reason is absent from the JSON body.
func newAvailabilityResponse(available bool, dealershipID, serviceTypeID uuid.UUID, startTime, endTime time.Time, durationMinutes int, technicianIDs, serviceBayIDs []uuid.UUID, reason string) AvailabilityResponse {
	return AvailabilityResponse{
		Available:            available,
		DealershipID:         dealershipID,
		ServiceTypeID:        serviceTypeID,
		StartTime:            startTime,
		EndTime:              endTime,
		DurationMinutes:      durationMinutes,
		CandidateTechnicians: technicianIDs,
		CandidateServiceBays: serviceBayIDs,
		Reason:               reason,
	}
}

// newDealershipResponse maps a dealership entity onto the response value.
func newDealershipResponse(d model.Dealership) DealershipResponse {
	return DealershipResponse{
		ID:       d.ID,
		Name:     d.Name,
		Timezone: d.Timezone,
	}
}

// newServiceTypeResponse maps a service type entity onto the response value.
func newServiceTypeResponse(s model.ServiceType) ServiceTypeResponse {
	return ServiceTypeResponse{
		ID:              s.ID,
		Name:            s.Name,
		DurationMinutes: s.DurationMinutes,
	}
}
