package scheduler

import (
	"time"

	"github.com/google/uuid"
)

// Dealership represents a physical service location.
type Dealership struct {
	// ID is the unique identifier of the dealership.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// Name is the name of the dealership.
	Name string `gorm::"column:name"`
	// Timezone is the IANA timezone identifier for the dealership.
	Timezone string `gorm::"column:timezone"`
}

// TableName returns the table name for Dealership.
func (Dealership) TableName() string {
	return "dealerships"
}

// DealershipOperatingHours defines when the dealership provides service operations.
type DealershipOperatingHours struct {
	// ID is the unique identifier of the operating hours record.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// DealershipID is the identifier of the dealership.
	DealershipID uuid.UUID `gorm::"type:uuid;column:dealership_id"`
	// Weekday represents the day of the week (Monday=1, ..., Sunday=7).
	Weekday int16 `gorm::"column:weekday"`
	// StartTime is the opening time.
	StartTime time.Time `gorm::"column:start_time"`
	// EndTime is the closing time.
	EndTime time.Time `gorm::"column:end_time"`
}

// TableName returns the table name for DealershipOperatingHours.
func (DealershipOperatingHours) TableName() string {
	return "dealership_operating_hours"
}

// Resource represents a schedulable entity (Technician or ServiceBay).
type Resource struct {
	// ID is the unique identifier of the resource.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// DealershipID is the identifier of the dealership this resource belongs to.
	DealershipID uuid.UUID `gorm::"type:uuid;column:dealership_id"`
	// ResourceType is the type of resource ('TECHNICIAN' or 'SERVICE_BAY').
	ResourceType string `gorm::"column:resource_type"`
	// Status is the status of the resource (e.g., 'ACTIVE').
	Status string `gorm::"column:status"`
}

// TableName returns the table name for Resource.
func (Resource) TableName() string {
	return "resources"
}

// Technician represents an employee qualified to perform specific services.
type Technician struct {
	// ResourceID is the underlying resource identifier.
	ResourceID uuid.UUID `gorm::"type:uuid;primaryKey;column:resource_id"`
	// Name is the technician's full name.
	Name string `gorm::"column:name"`
}

// TableName returns the table name for Technician.
func (Technician) TableName() string {
	return "technicians"
}

// TechnicianQualification maps a technician to supported service types.
type TechnicianQualification struct {
	// TechnicianID is the identifier of the technician.
	TechnicianID uuid.UUID `gorm::"type:uuid;primaryKey;column:technician_id"`
	// ServiceTypeID is the identifier of the service type.
	ServiceTypeID uuid.UUID `gorm::"type:uuid;primaryKey;column:service_type_id"`
	// ValidUntil is the optional expiration date of the qualification.
	ValidUntil *time.Time `gorm::"column:valid_until"`
}

// TableName returns the table name for TechnicianQualification.
func (TechnicianQualification) TableName() string {
	return "technician_qualifications"
}

// TechnicianWorkSchedule defines working hours for a technician.
type TechnicianWorkSchedule struct {
	// ID is the unique identifier of the work schedule record.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// TechnicianID is the identifier of the technician.
	TechnicianID uuid.UUID `gorm::"type:uuid;column:technician_id"`
	// Weekday represents the day of the week (Monday=1, ..., Sunday=7).
	Weekday int16 `gorm::"column:weekday"`
	// StartTime is the shift start time.
	StartTime string `gorm::"column:start_time"`
	// EndTime is the shift end time.
	EndTime string `gorm::"column:end_time"`
}

// TableName returns the table name for TechnicianWorkSchedule.
func (TechnicianWorkSchedule) TableName() string {
	return "technician_work_schedule"
}

// ServiceBay represents a physical workspace within a dealership.
type ServiceBay struct {
	// ResourceID is the underlying resource identifier.
	ResourceID uuid.UUID `gorm::"type:uuid;primaryKey;column:resource_id"`
	// Name is the name of the service bay.
	Name string `gorm::"column:name"`
	// BayType is the classification type of the service bay.
	BayType string `gorm::"column:bay_type"`
}

// TableName returns the table name for ServiceBay.
func (ServiceBay) TableName() string {
	return "service_bays"
}

// ServiceBayServiceType maps a service bay to supported service types.
type ServiceBayServiceType struct {
	// ServiceBayID is the identifier of the service bay.
	ServiceBayID uuid.UUID `gorm::"type:uuid;primaryKey;column:service_bay_id"`
	// ServiceTypeID is the identifier of the supported service type.
	ServiceTypeID uuid.UUID `gorm::"type:uuid;primaryKey;column:service_type_id"`
}

// TableName returns the table name for ServiceBayServiceType.
func (ServiceBayServiceType) TableName() string {
	return "service_bay_service_types"
}

// ServiceBayWorkSchedule defines working hours for a service bay.
type ServiceBayWorkSchedule struct {
	// ID is the unique identifier of the work schedule record.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// ServiceBayID is the identifier of the service bay.
	ServiceBayID uuid.UUID `gorm::"type:uuid;column:service_bay_id"`
	// Weekday represents the day of the week (Monday=1, ..., Sunday=7).
	Weekday int16 `gorm::"column:weekday"`
	// StartTime is the operating start time.
	StartTime string `gorm::"column:start_time"`
	// EndTime is the operating end time.
	EndTime string `gorm::"column:end_time"`
}

// TableName returns the table name for ServiceBayWorkSchedule.
func (ServiceBayWorkSchedule) TableName() string {
	return "service_bay_work_schedule"
}

// ResourceUnavailability represents temporary resource unavailability.
type ResourceUnavailability struct {
	// ID is the unique identifier of the unavailability record.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// ResourceID is the identifier of the unavailable resource.
	ResourceID uuid.UUID `gorm::"type:uuid;column:resource_id"`
	// StartTime is the start of the unavailable period.
	StartTime time.Time `gorm::"column:start_time"`
	// EndTime is the end of the unavailable period.
	EndTime time.Time `gorm::"column:end_time"`
	// Reason describes why the resource is unavailable.
	Reason *string `gorm::"column:reason"`
}

// TableName returns the table name for ResourceUnavailability.
func (ResourceUnavailability) TableName() string {
	return "resource_unavailability"
}

// ServiceType represents a type of maintenance or repair service.
type ServiceType struct {
	// ID is the unique identifier of the service type.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// Name is the name of the service type.
	Name string `gorm::"column:name"`
	// DurationMinutes is the fixed duration of the service in minutes.
	DurationMinutes int `gorm::"column:duration_minutes"`
}

// TableName returns the table name for ServiceType.
func (ServiceType) TableName() string {
	return "service_types"
}

// Customer represents a person requesting the service.
type Customer struct {
	// ID is the unique identifier of the customer.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// Name is the customer's full name.
	Name string `gorm::"column:name"`
	// Email is the optional email address of the customer.
	Email *string `gorm::"column:email"`
}

// TableName returns the table name for Customer.
func (Customer) TableName() string {
	return "customers"
}

// Vehicle represents a vehicle associated with a customer.
type Vehicle struct {
	// ID is the unique identifier of the vehicle.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id"`
	// CustomerID is the identifier of the owner customer.
	CustomerID uuid.UUID `gorm::"type:uuid;column:customer_id"`
	// RegistrationNumber is the license plate or registration identifier.
	RegistrationNumber string `gorm::"column:registration_number"`
	// Make is the manufacturer make of the vehicle.
	Make *string `gorm::"column:make"`
	// Model is the model name of the vehicle.
	Model *string `gorm::"column:model"`
}

// TableName returns the table name for Vehicle.
func (Vehicle) TableName() string {
	return "vehicles"
}

// Appointment represents a confirmed booking.
type Appointment struct {
	// ID is the unique identifier of the appointment.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id;default:gen_random_uuid()"`
	// CustomerID is the identifier of the customer.
	CustomerID uuid.UUID `gorm::"type:uuid;column:customer_id"`
	// VehicleID is the identifier of the vehicle being serviced.
	VehicleID uuid.UUID `gorm::"type:uuid;column:vehicle_id"`
	// DealershipID is the identifier of the dealership location.
	DealershipID uuid.UUID `gorm::"type:uuid;column:dealership_id"`
	// ServiceTypeID is the identifier of the service type being performed.
	ServiceTypeID uuid.UUID `gorm::"type:uuid;column:service_type_id"`
	// StartTime is the start timestamp of the appointment.
	StartTime time.Time `gorm::"column:start_time"`
	// EndTime is the end timestamp of the appointment.
	EndTime time.Time `gorm::"column:end_time"`
	// DurationMinutes is the duration of the appointment in minutes.
	DurationMinutes int `gorm::"column:duration_minutes"`
	// Status is the current lifecycle status of the appointment.
	Status string `gorm::"column:status"`
	// CreatedAt is the creation timestamp.
	CreatedAt time.Time `gorm::"column:created_at"`
}

// TableName returns the table name for Appointment.
func (Appointment) TableName() string {
	return "appointments"
}

// ResourceAllocation represents the reservation of a resource for an appointment.
type ResourceAllocation struct {
	// ID is the unique identifier of the resource allocation.
	ID uuid.UUID `gorm::"type:uuid;primaryKey;column:id;default:gen_random_uuid()"`
	// AppointmentID is the identifier of the associated appointment.
	AppointmentID uuid.UUID `gorm::"type:uuid;column:appointment_id"`
	// ResourceID is the identifier of the allocated resource.
	ResourceID uuid.UUID `gorm::"type:uuid;column:resource_id"`
	// TimeRange is the reserved time range representation.
	TimeRange string `gorm::"column:time_range"`
	// Status is the allocation status.
	Status string `gorm::"column:status"`
}

// TableName returns the table name for ResourceAllocation.
func (ResourceAllocation) TableName() string {
	return "resource_allocations"
}

// CreateAppointmentRequest is the request payload for booking an appointment.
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

// AppointmentResources holds allocated resource IDs for an appointment.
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

// CheckAvailabilityRequest is the request payload to check resource availability.
type CheckAvailabilityRequest struct {
	// DealershipID is the target dealership identifier.
	DealershipID uuid.UUID `json:"dealershipId"`
	// ServiceTypeID is the service type identifier.
	ServiceTypeID uuid.UUID `json:"serviceTypeId"`
	// StartTime is the desired start time.
	StartTime time.Time `json:"startTime"`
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

// AppointmentFilter defines filters for listing appointments.
type AppointmentFilter struct {
	// CustomerID filters appointments by customer ID.
	CustomerID *uuid.UUID `json:"customerId,omitempty"`
	// DealershipID filters appointments by dealership ID.
	DealershipID *uuid.UUID `json:"dealershipId,omitempty"`
	// Status filters appointments by status.
	Status *string `json:"status,omitempty"`
}
