package service

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAllocation builds a model.ResourceAllocation for the mapper tests.
func newAllocation(appointmentID, resourceID uuid.UUID, resourceType, status string) model.ResourceAllocation {
	return model.ResourceAllocation{
		ID:            uuid.New(),
		AppointmentID: appointmentID,
		ResourceID:    resourceID,
		TimeRange:     "[2026-12-15T08:00:00Z,2026-12-15T09:00:00Z)",
		Status:        status,
		ResourceType:  resourceType,
	}
}

// TestResourcesFromAllocations pins the ACTIVE-only filtering, first-wins
// selection, and unknown-resource-type error of resourcesFromAllocations.
func TestResourcesFromAllocations(t *testing.T) {
	appointmentID := uuid.New()
	technicianID := uuid.New()
	otherTechnicianID := uuid.New()
	bayID := uuid.New()
	otherBayID := uuid.New()

	tests := []struct {
		// name is the subtest name.
		name string
		// allocations is the input to map.
		allocations []model.ResourceAllocation
		// wantTechnicianID is the expected technician result.
		wantTechnicianID uuid.UUID
		// wantServiceBayID is the expected service bay result.
		wantServiceBayID uuid.UUID
		// wantErrType is the resource type quoted in the expected error message.
		wantErrType string
		// wantErr reports whether resourcesFromAllocations must fail.
		wantErr bool
	}{
		{
			name:             "empty slice yields nil ids",
			allocations:      []model.ResourceAllocation{},
			wantTechnicianID: uuid.Nil,
			wantServiceBayID: uuid.Nil,
		},
		{
			name: "inactive technician only",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, technicianID, "TECHNICIAN", "INACTIVE"),
			},
			wantTechnicianID: uuid.Nil,
			wantServiceBayID: uuid.Nil,
		},
		{
			name: "inactive technician ignored while active colleague maps",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, technicianID, "TECHNICIAN", "INACTIVE"),
				newAllocation(appointmentID, otherTechnicianID, "TECHNICIAN", "ACTIVE"),
			},
			wantTechnicianID: otherTechnicianID,
			wantServiceBayID: uuid.Nil,
		},
		{
			name: "inactive with unknown type is skipped without error",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, technicianID, "MYSTERY", "INACTIVE"),
			},
			wantTechnicianID: uuid.Nil,
			wantServiceBayID: uuid.Nil,
		},
		{
			name: "empty resource type errors",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, technicianID, "", "ACTIVE"),
			},
			wantTechnicianID: uuid.Nil,
			wantServiceBayID: uuid.Nil,
			wantErrType:      "",
			wantErr:          true,
		},
		{
			name: "unknown resource type errors",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, technicianID, "TECHNICIAN", "ACTIVE"),
				newAllocation(appointmentID, bayID, "MYSTERY", "ACTIVE"),
			},
			wantTechnicianID: uuid.Nil,
			wantServiceBayID: uuid.Nil,
			wantErrType:      "MYSTERY",
			wantErr:          true,
		},
		{
			name: "two active technicians first wins",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, technicianID, "TECHNICIAN", "ACTIVE"),
				newAllocation(appointmentID, otherTechnicianID, "TECHNICIAN", "ACTIVE"),
			},
			wantTechnicianID: technicianID,
			wantServiceBayID: uuid.Nil,
		},
		{
			name: "two active bays first wins",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, bayID, "SERVICE_BAY", "ACTIVE"),
				newAllocation(appointmentID, otherBayID, "SERVICE_BAY", "ACTIVE"),
			},
			wantTechnicianID: uuid.Nil,
			wantServiceBayID: bayID,
		},
		{
			name: "technician only leaves bay nil",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, technicianID, "TECHNICIAN", "ACTIVE"),
			},
			wantTechnicianID: technicianID,
			wantServiceBayID: uuid.Nil,
		},
		{
			name: "bay only leaves technician nil",
			allocations: []model.ResourceAllocation{
				newAllocation(appointmentID, bayID, "SERVICE_BAY", "ACTIVE"),
			},
			wantTechnicianID: uuid.Nil,
			wantServiceBayID: bayID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotTechnicianID, gotServiceBayID, err := resourcesFromAllocations(appointmentID, tt.allocations)

			assert.Equal(t, tt.wantTechnicianID, gotTechnicianID)
			assert.Equal(t, tt.wantServiceBayID, gotServiceBayID)
			if !tt.wantErr {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), appointmentID.String())
			assert.Contains(t, err.Error(), fmt.Sprintf("resource type %q", tt.wantErrType))
		})
	}
}

// fullyPopulatedAppointment returns a model.Appointment with every field set
// for the response mapper tests.
func fullyPopulatedAppointment() model.Appointment {
	start := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	return model.Appointment{
		ID:              uuid.New(),
		CustomerID:      uuid.New(),
		VehicleID:       uuid.New(),
		DealershipID:    uuid.New(),
		ServiceTypeID:   uuid.New(),
		StartTime:       start,
		EndTime:         start.Add(45 * time.Minute),
		DurationMinutes: 45,
		Status:          "CONFIRMED",
		CreatedAt:       time.Date(2026, 12, 1, 10, 20, 30, 0, time.UTC),
	}
}

// TestNewAppointmentResponse asserts the 1:1 field copy from the appointment
// entity and the deliberate absence of omitempty drift on uuid.Nil resources.
func TestNewAppointmentResponse(t *testing.T) {
	t.Run("copies every field", func(t *testing.T) {
		appt := fullyPopulatedAppointment()
		technicianID := uuid.New()
		bayID := uuid.New()

		got := newAppointmentResponse(appt, technicianID, bayID)

		want := AppointmentResponse{
			ID:              appt.ID,
			Status:          appt.Status,
			CustomerID:      appt.CustomerID,
			VehicleID:       appt.VehicleID,
			DealershipID:    appt.DealershipID,
			ServiceTypeID:   appt.ServiceTypeID,
			StartTime:       appt.StartTime,
			EndTime:         appt.EndTime,
			DurationMinutes: appt.DurationMinutes,
			Resources: AppointmentResources{
				TechnicianID: technicianID,
				ServiceBayID: bayID,
			},
			CreatedAt: appt.CreatedAt,
		}
		assert.Equal(t, want, got)
	})

	t.Run("uuid.Nil resources stay zero", func(t *testing.T) {
		appt := fullyPopulatedAppointment()

		got := newAppointmentResponse(appt, uuid.Nil, uuid.Nil)

		assert.Equal(t, AppointmentResources{}, got.Resources)

		// The zero ids must serialise, never be dropped: the fields carry no
		// omitempty tag as part of the wire contract.
		body, err := json.Marshal(got.Resources)
		require.NoError(t, err)
		assert.JSONEq(t,
			`{"technicianId":"00000000-0000-0000-0000-000000000000","serviceBayId":"00000000-0000-0000-0000-000000000000"}`,
			string(body),
		)
	})
}

// TestNewAppointmentResponses asserts order preservation, per-appointment
// allocation grouping, the non-nil empty slice wire contract, and error
// propagation from unknown resource types.
func TestNewAppointmentResponses(t *testing.T) {
	t.Run("preserves order and groups allocations", func(t *testing.T) {
		withBoth := fullyPopulatedAppointment()
		technicianID := uuid.New()
		bayID := uuid.New()

		bayOnly := fullyPopulatedAppointment()
		bayOnlyID := uuid.New()

		withoutAny := fullyPopulatedAppointment()

		appointments := []model.Appointment{withBoth, bayOnly, withoutAny}
		allocations := []model.ResourceAllocation{
			newAllocation(bayOnly.ID, bayOnlyID, "SERVICE_BAY", "ACTIVE"),
			newAllocation(withBoth.ID, technicianID, "TECHNICIAN", "ACTIVE"),
			newAllocation(withBoth.ID, bayID, "SERVICE_BAY", "ACTIVE"),
		}

		got, err := newAppointmentResponses(appointments, allocations)
		require.NoError(t, err)
		require.Len(t, got, 3)

		assert.Equal(t, withBoth.ID, got[0].ID)
		assert.Equal(t, technicianID, got[0].Resources.TechnicianID)
		assert.Equal(t, bayID, got[0].Resources.ServiceBayID)

		assert.Equal(t, bayOnly.ID, got[1].ID)
		assert.Equal(t, uuid.Nil, got[1].Resources.TechnicianID)
		assert.Equal(t, bayOnlyID, got[1].Resources.ServiceBayID)

		assert.Equal(t, withoutAny.ID, got[2].ID)
		assert.Equal(t, uuid.Nil, got[2].Resources.TechnicianID)
		assert.Equal(t, uuid.Nil, got[2].Resources.ServiceBayID)
	})

	t.Run("empty input returns empty non-nil slice", func(t *testing.T) {
		got, err := newAppointmentResponses(nil, nil)

		require.NoError(t, err)
		assert.NotNil(t, got, "the wire contract encodes [] not null")
		assert.Empty(t, got)
	})

	t.Run("unknown resource type returns error", func(t *testing.T) {
		appt := fullyPopulatedAppointment()
		allocations := []model.ResourceAllocation{
			newAllocation(appt.ID, uuid.New(), "MYSTERY", "ACTIVE"),
		}

		got, err := newAppointmentResponses([]model.Appointment{appt}, allocations)

		assert.Nil(t, got)
		require.Error(t, err)
		assert.Contains(t, err.Error(), appt.ID.String())
	})
}

// TestNewAvailabilityResponse asserts the availability mapper copies every
// input field onto the response, passing candidate slices through untouched.
func TestNewAvailabilityResponse(t *testing.T) {
	dealershipID := uuid.New()
	serviceTypeID := uuid.New()
	technicianID := uuid.New()
	bayID := uuid.New()
	start := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	end := start.Add(60 * time.Minute)

	got := newAvailabilityResponse(
		true,
		dealershipID,
		serviceTypeID,
		start,
		end,
		60,
		[]uuid.UUID{technicianID},
		[]uuid.UUID{bayID},
		"some reason",
	)

	want := AvailabilityResponse{
		Available:            true,
		DealershipID:         dealershipID,
		ServiceTypeID:        serviceTypeID,
		StartTime:            start,
		EndTime:              end,
		DurationMinutes:      60,
		CandidateTechnicians: []uuid.UUID{technicianID},
		CandidateServiceBays: []uuid.UUID{bayID},
		Reason:               "some reason",
	}
	assert.Equal(t, want, got)

	t.Run("nil candidate slices pass through", func(t *testing.T) {
		got := newAvailabilityResponse(false, dealershipID, serviceTypeID, start, end, 60, nil, nil, "none")

		assert.Nil(t, got.CandidateTechnicians)
		assert.Nil(t, got.CandidateServiceBays)
	})
}

// TestNewDealershipResponse asserts the dealership entity is copied field by
// field onto the response.
func TestNewDealershipResponse(t *testing.T) {
	dealership := model.Dealership{
		ID:       uuid.New(),
		Name:     "North Garage",
		Timezone: "Europe/Berlin",
	}

	got := newDealershipResponse(dealership)

	assert.Equal(t, DealershipResponse{
		ID:       dealership.ID,
		Name:     dealership.Name,
		Timezone: dealership.Timezone,
	}, got)
}

// TestNewServiceTypeResponse asserts the service type entity is copied field
// by field onto the response, including the duration.
func TestNewServiceTypeResponse(t *testing.T) {
	serviceType := model.ServiceType{
		ID:              uuid.New(),
		Name:            "Brake inspection",
		DurationMinutes: 30,
	}

	got := newServiceTypeResponse(serviceType)

	assert.Equal(t, ServiceTypeResponse{
		ID:              serviceType.ID,
		Name:            serviceType.Name,
		DurationMinutes: serviceType.DurationMinutes,
	}, got)
}
