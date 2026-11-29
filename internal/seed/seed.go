// Package seed holds the fixed identifiers and the master-data seeding routine
// used by the development database and the scheduler's tests. It is a client of
// scheduler/model and the db helpers only, so tooling and HTTP clients can use
// the seed data without importing the scheduler's composition root.
package seed

import (
	"context"
	"fmt"

	dbprovider "github.com/duongcongtoai/keyloop/db/gorm"
	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

// SeedDealershipID is the primary test dealership UUID.
var SeedDealershipID = uuid.MustParse("11111111-1111-1111-1111-111111111111")

// SeedServiceTypeOilChangeID is the test oil change service type UUID.
var SeedServiceTypeOilChangeID = uuid.MustParse("22222222-2222-2222-2222-222222222221")

// SeedServiceTypeBrakeID is the test brake service type UUID.
var SeedServiceTypeBrakeID = uuid.MustParse("22222222-2222-2222-2222-222222222222")

// SeedServiceTypeMajorID is the test major service type UUID.
var SeedServiceTypeMajorID = uuid.MustParse("22222222-2222-2222-2222-222222222223")

// SeedCustomerID is the primary test customer UUID.
var SeedCustomerID = uuid.MustParse("33333333-3333-3333-3333-333333333331")

// SeedCustomer2ID is the secondary test customer UUID.
var SeedCustomer2ID = uuid.MustParse("33333333-3333-3333-3333-333333333332")

// SeedVehicle1ID is the primary test vehicle UUID.
var SeedVehicle1ID = uuid.MustParse("44444444-4444-4444-4444-444444444441")

// SeedVehicle2ID is the secondary test vehicle UUID.
var SeedVehicle2ID = uuid.MustParse("44444444-4444-4444-4444-444444444442")

// SeedTech1ID is the primary test technician UUID.
var SeedTech1ID = uuid.MustParse("55555555-5555-5555-5555-555555555551")

// SeedTech2ID is the secondary test technician UUID.
var SeedTech2ID = uuid.MustParse("55555555-5555-5555-5555-555555555552")

// SeedBay1ID is the primary test service bay UUID.
var SeedBay1ID = uuid.MustParse("66666666-6666-6666-6666-666666666661")

// SeedBay2ID is the secondary test service bay UUID.
var SeedBay2ID = uuid.MustParse("66666666-6666-6666-6666-666666666662")

// SeedData seeds the database with initial test entities idempotently. It also
// clears prior bookings for the seeded dealership, so repeated seeding and
// repeated harness runs start from free slots instead of colliding with the
// appointments a previous run left behind. Every database failure is logged at
// Debug with the table it was writing before it is wrapped and returned; seeding
// is not the layer that decides a failure is terminal.
func SeedData(ctx context.Context, provider dbprovider.Provider, logger zerolog.Logger) error {
	log := logger.With().Str("func", "SeedData").Logger()
	return provider.Transaction(ctx, func(txCtx context.Context) error {
		db := provider.GetDB(txCtx)

		// 0. Remove bookings from previous seeding or harness runs. The
		// no_overlapping_resource_allocations exclusion constraint is partial
		// (WHERE status = 'ACTIVE') on resource_allocations, and that table cascades
		// from appointments, so deleting the appointment is sufficient and atomic.
		// Without this, a second harness run collides with the slots the first one left.
		if err := db.Where("dealership_id = ?", SeedDealershipID).Delete(&model.Appointment{}).Error; err != nil {
			log.Debug().
				Str("dealership_id", SeedDealershipID.String()).
				Err(err).
				Msg("delete appointments failed")
			return fmt.Errorf("failed to delete existing appointments: %w", err)
		}

		// 1. Clean up existing seeded schedule rows to ensure idempotency
		if err := db.Where("dealership_id = ?", SeedDealershipID).Delete(&model.DealershipOperatingHours{}).Error; err != nil {
			log.Debug().
				Str("dealership_id", SeedDealershipID.String()).
				Err(err).
				Msg("delete operating hours failed")
			return fmt.Errorf("failed to delete existing operating hours: %w", err)
		}
		if err := db.Where("technician_id IN ?", []uuid.UUID{SeedTech1ID, SeedTech2ID}).Delete(&model.TechnicianWorkSchedule{}).Error; err != nil {
			log.Debug().
				Err(err).
				Msg("delete technician work schedules failed")
			return fmt.Errorf("failed to delete existing technician work schedules: %w", err)
		}
		if err := db.Where("service_bay_id IN ?", []uuid.UUID{SeedBay1ID, SeedBay2ID}).Delete(&model.ServiceBayWorkSchedule{}).Error; err != nil {
			log.Debug().
				Err(err).
				Msg("delete service bay work schedules failed")
			return fmt.Errorf("failed to delete existing service bay work schedules: %w", err)
		}

		dealership := model.Dealership{
			ID:       SeedDealershipID,
			Name:     "Berlin Central Dealership",
			Timezone: "Europe/Berlin",
		}
		if err := db.Save(&dealership).Error; err != nil {
			log.Debug().
				Str("dealership_id", dealership.ID.String()).
				Err(err).
				Msg("save dealership failed")
			return fmt.Errorf("failed to seed dealership: %w", err)
		}

		for weekday := int16(1); weekday <= 7; weekday++ {
			ohID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("operating-hours-%s-%d", SeedDealershipID, weekday)))
			oh := model.DealershipOperatingHours{
				ID:           ohID,
				DealershipID: SeedDealershipID,
				Weekday:      weekday,
				StartTime:    model.ClockTime{Hour: 8},
				EndTime:      model.ClockTime{Hour: 18},
			}
			if err := db.Save(&oh).Error; err != nil {
				log.Debug().
					Str("operating_hours_id", oh.ID.String()).
					Int("weekday", int(oh.Weekday)).
					Err(err).
					Msg("save operating hours failed")
				return fmt.Errorf("failed to seed operating hours: %w", err)
			}
		}

		services := []model.ServiceType{
			{ID: SeedServiceTypeOilChangeID, Name: "Oil Change", DurationMinutes: 45},
			{ID: SeedServiceTypeBrakeID, Name: "Brake Service", DurationMinutes: 90},
			{ID: SeedServiceTypeMajorID, Name: "Major Inspection", DurationMinutes: 180},
		}

		for _, st := range services {
			if err := db.Save(&st).Error; err != nil {
				log.Debug().
					Str("service_type_id", st.ID.String()).
					Err(err).
					Msg("save service type failed")
				return fmt.Errorf("failed to seed service type: %w", err)
			}
		}

		cust1 := model.Customer{ID: SeedCustomerID, Name: "Alice Smith", Email: nil}
		cust2 := model.Customer{ID: SeedCustomer2ID, Name: "Bob Jones", Email: nil}
		if err := db.Save(&cust1).Error; err != nil {
			log.Debug().
				Str("customer_id", cust1.ID.String()).
				Err(err).
				Msg("save customer failed")
			return fmt.Errorf("failed to seed customer 1: %w", err)
		}
		if err := db.Save(&cust2).Error; err != nil {
			log.Debug().
				Str("customer_id", cust2.ID.String()).
				Err(err).
				Msg("save customer failed")
			return fmt.Errorf("failed to seed customer 2: %w", err)
		}

		veh1 := model.Vehicle{ID: SeedVehicle1ID, CustomerID: SeedCustomerID, RegistrationNumber: "B-AB-1234", Make: nil, Model: nil}
		veh2 := model.Vehicle{ID: SeedVehicle2ID, CustomerID: SeedCustomer2ID, RegistrationNumber: "B-CD-5678", Make: nil, Model: nil}
		if err := db.Save(&veh1).Error; err != nil {
			log.Debug().
				Str("vehicle_id", veh1.ID.String()).
				Err(err).
				Msg("save vehicle failed")
			return fmt.Errorf("failed to seed vehicle 1: %w", err)
		}
		if err := db.Save(&veh2).Error; err != nil {
			log.Debug().
				Str("vehicle_id", veh2.ID.String()).
				Err(err).
				Msg("save vehicle failed")
			return fmt.Errorf("failed to seed vehicle 2: %w", err)
		}

		resTech1 := model.Resource{ID: SeedTech1ID, DealershipID: SeedDealershipID, ResourceType: "TECHNICIAN", Status: "ACTIVE"}
		resTech2 := model.Resource{ID: SeedTech2ID, DealershipID: SeedDealershipID, ResourceType: "TECHNICIAN", Status: "ACTIVE"}
		resBay1 := model.Resource{ID: SeedBay1ID, DealershipID: SeedDealershipID, ResourceType: "SERVICE_BAY", Status: "ACTIVE"}
		resBay2 := model.Resource{ID: SeedBay2ID, DealershipID: SeedDealershipID, ResourceType: "SERVICE_BAY", Status: "ACTIVE"}

		if err := db.Save(&resTech1).Error; err != nil {
			log.Debug().
				Str("resource_id", resTech1.ID.String()).
				Err(err).
				Msg("save technician resource failed")
			return fmt.Errorf("failed to seed resource tech 1: %w", err)
		}
		if err := db.Save(&resTech2).Error; err != nil {
			log.Debug().
				Str("resource_id", resTech2.ID.String()).
				Err(err).
				Msg("save technician resource failed")
			return fmt.Errorf("failed to seed resource tech 2: %w", err)
		}
		if err := db.Save(&resBay1).Error; err != nil {
			log.Debug().
				Str("resource_id", resBay1.ID.String()).
				Err(err).
				Msg("save service bay resource failed")
			return fmt.Errorf("failed to seed resource bay 1: %w", err)
		}
		if err := db.Save(&resBay2).Error; err != nil {
			log.Debug().
				Str("resource_id", resBay2.ID.String()).
				Err(err).
				Msg("save service bay resource failed")
			return fmt.Errorf("failed to seed resource bay 2: %w", err)
		}

		tech1 := model.Technician{ResourceID: SeedTech1ID, Name: "John Mechanic"}
		tech2 := model.Technician{ResourceID: SeedTech2ID, Name: "Jane Expert"}
		if err := db.Save(&tech1).Error; err != nil {
			log.Debug().
				Str("technician_id", tech1.ResourceID.String()).
				Err(err).
				Msg("save technician failed")
			return fmt.Errorf("failed to seed technician 1: %w", err)
		}
		if err := db.Save(&tech2).Error; err != nil {
			log.Debug().
				Str("technician_id", tech2.ResourceID.String()).
				Err(err).
				Msg("save technician failed")
			return fmt.Errorf("failed to seed technician 2: %w", err)
		}

		bay1 := model.ServiceBay{ResourceID: SeedBay1ID, Name: "Bay 1", BayType: "GENERAL"}
		bay2 := model.ServiceBay{ResourceID: SeedBay2ID, Name: "Bay 2", BayType: "HEAVY"}
		if err := db.Save(&bay1).Error; err != nil {
			log.Debug().
				Str("service_bay_id", bay1.ResourceID.String()).
				Err(err).
				Msg("save service bay failed")
			return fmt.Errorf("failed to seed bay 1: %w", err)
		}
		if err := db.Save(&bay2).Error; err != nil {
			log.Debug().
				Str("service_bay_id", bay2.ResourceID.String()).
				Err(err).
				Msg("save service bay failed")
			return fmt.Errorf("failed to seed bay 2: %w", err)
		}

		q1 := model.TechnicianQualification{TechnicianID: SeedTech1ID, ServiceTypeID: SeedServiceTypeOilChangeID, ValidUntil: nil}
		q2 := model.TechnicianQualification{TechnicianID: SeedTech1ID, ServiceTypeID: SeedServiceTypeBrakeID, ValidUntil: nil}
		q3 := model.TechnicianQualification{TechnicianID: SeedTech2ID, ServiceTypeID: SeedServiceTypeMajorID, ValidUntil: nil}
		if err := db.Save(&q1).Error; err != nil {
			log.Debug().
				Str("technician_id", q1.TechnicianID.String()).
				Str("service_type_id", q1.ServiceTypeID.String()).
				Err(err).
				Msg("save technician qualification failed")
			return fmt.Errorf("failed to seed qualification 1: %w", err)
		}
		if err := db.Save(&q2).Error; err != nil {
			log.Debug().
				Str("technician_id", q2.TechnicianID.String()).
				Str("service_type_id", q2.ServiceTypeID.String()).
				Err(err).
				Msg("save technician qualification failed")
			return fmt.Errorf("failed to seed qualification 2: %w", err)
		}
		if err := db.Save(&q3).Error; err != nil {
			log.Debug().
				Str("technician_id", q3.TechnicianID.String()).
				Str("service_type_id", q3.ServiceTypeID.String()).
				Err(err).
				Msg("save technician qualification failed")
			return fmt.Errorf("failed to seed qualification 3: %w", err)
		}

		bs1 := model.ServiceBayServiceType{ServiceBayID: SeedBay1ID, ServiceTypeID: SeedServiceTypeOilChangeID}
		bs2 := model.ServiceBayServiceType{ServiceBayID: SeedBay1ID, ServiceTypeID: SeedServiceTypeBrakeID}
		bs3 := model.ServiceBayServiceType{ServiceBayID: SeedBay2ID, ServiceTypeID: SeedServiceTypeMajorID}
		if err := db.Save(&bs1).Error; err != nil {
			log.Debug().
				Str("service_bay_id", bs1.ServiceBayID.String()).
				Str("service_type_id", bs1.ServiceTypeID.String()).
				Err(err).
				Msg("save bay service type failed")
			return fmt.Errorf("failed to seed bay service type 1: %w", err)
		}
		if err := db.Save(&bs2).Error; err != nil {
			log.Debug().
				Str("service_bay_id", bs2.ServiceBayID.String()).
				Str("service_type_id", bs2.ServiceTypeID.String()).
				Err(err).
				Msg("save bay service type failed")
			return fmt.Errorf("failed to seed bay service type 2: %w", err)
		}
		if err := db.Save(&bs3).Error; err != nil {
			log.Debug().
				Str("service_bay_id", bs3.ServiceBayID.String()).
				Str("service_type_id", bs3.ServiceTypeID.String()).
				Err(err).
				Msg("save bay service type failed")
			return fmt.Errorf("failed to seed bay service type 3: %w", err)
		}

		for _, techID := range []uuid.UUID{SeedTech1ID, SeedTech2ID} {
			for w := int16(1); w <= 5; w++ {
				wsID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("tech-schedule-%s-%d", techID, w)))
				ws := model.TechnicianWorkSchedule{
					ID:           wsID,
					TechnicianID: techID,
					Weekday:      w,
					StartTime:    model.ClockTime{Hour: 8},
					EndTime:      model.ClockTime{Hour: 17},
				}
				if err := db.Save(&ws).Error; err != nil {
					log.Debug().
						Str("work_schedule_id", ws.ID.String()).
						Str("technician_id", ws.TechnicianID.String()).
						Int("weekday", int(ws.Weekday)).
						Err(err).
						Msg("save technician work schedule failed")
					return fmt.Errorf("failed to seed technician work schedule: %w", err)
				}
			}
		}

		for _, bayID := range []uuid.UUID{SeedBay1ID, SeedBay2ID} {
			for w := int16(1); w <= 5; w++ {
				bwsID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("bay-schedule-%s-%d", bayID, w)))
				bws := model.ServiceBayWorkSchedule{
					ID:           bwsID,
					ServiceBayID: bayID,
					Weekday:      w,
					StartTime:    model.ClockTime{Hour: 8},
					EndTime:      model.ClockTime{Hour: 18},
				}
				if err := db.Save(&bws).Error; err != nil {
					log.Debug().
						Str("work_schedule_id", bws.ID.String()).
						Str("service_bay_id", bws.ServiceBayID.String()).
						Int("weekday", int(bws.Weekday)).
						Err(err).
						Msg("save service bay work schedule failed")
					return fmt.Errorf("failed to seed service bay work schedule: %w", err)
				}
			}
		}

		return nil
	})
}
