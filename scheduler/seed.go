package scheduler

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
)

// SeedDealershipID is the test dealership UUID.
var SeedDealershipID = uuid.MustParse("11111111-1111-1111-1111-111111111111")

// SeedServiceTypeOilChangeID is the oil change service type UUID.
var SeedServiceTypeOilChangeID = uuid.MustParse("22222222-2222-2222-2222-222222222221")

// SeedServiceTypeBrakeID is the brake inspection service type UUID.
var SeedServiceTypeBrakeID = uuid.MustParse("22222222-2222-2222-2222-222222222222")

// SeedServiceTypeMajorID is the major service type UUID.
var SeedServiceTypeMajorID = uuid.MustParse("22222222-2222-2222-2222-222222222223")

// SeedCustomerID is the primary test customer UUID.
var SeedCustomerID = uuid.MustParse("33333333-3333-3333-3333-333333333331")

// SeedCustomer2ID is the secondary test customer UUID.
var SeedCustomer2ID = uuid.MustParse("33333333-3333-3333-3333-333333333332")

// SeedVehicle1ID is the primary test vehicle UUID.
var SeedVehicle1ID = uuid.MustParse("44444444-4444-4444-4444-444444444441")

// SeedVehicle2ID is the secondary test vehicle UUID.
var SeedVehicle2ID = uuid.MustParse("44444444-4444-4444-4444-4444-444444444442")

// SeedTech1ID is the primary test technician UUID.
var SeedTech1ID = uuid.MustParse("55555555-5555-5555-5555-555555555551")

// SeedTech2ID is the secondary test technician UUID.
var SeedTech2ID = uuid.MustParse("55555555-5555-5555-5555-555555555552")

// SeedBay1ID is the primary test service bay UUID.
var SeedBay1ID = uuid.MustParse("66666666-6666-6666-6666-666666666661")

// SeedBay2ID is the secondary test service bay UUID.
var SeedBay2ID = uuid.MustParse("66666666-6666-6666-6666-666666666662")

// SeedData seeds the database with initial test entities.
func SeedData(ctx context.Context, provider dbprovider.Provider) error {
	return provider.Transaction(ctx, func(txCtx context.Context) error {
		db := provider.GetDB(txCtx)

		dealership := Dealership{
			ID:       SeedDealershipID,
			Name:     "Berlin Central Dealership",
			Timezone: "Europe/Berlin",
		}
		if err := db.Save(&dealership).Error; err != nil {
			return fmt.Errorf("failed to seed dealership: %w", err)
		}

		for weekday := int16(1); weekday <= 7; weekday++ {
			oh := DealershipOperatingHours{
				ID:           uuid.New(),
				DealershipID: SeedDealershipID,
				Weekday:      weekday,
				StartTime:    time.Date(2000, 1, 1, 8, 0, 0, 0, time.UTC),
				EndTime:      time.Date(2000, 1, 1, 18, 0, 0, 0, time.UTC),
			}
			db.Save(&oh)
		}

		services := []ServiceType{
			{ID: SeedServiceTypeOilChangeID, Name: "Oil Change", DurationMinutes: 30},
			{ID: SeedServiceTypeBrakeID, Name: "Brake Inspection", DurationMinutes: 45},
			{ID: SeedServiceTypeMajorID, Name: "Major Service", DurationMinutes: 180},
		}
		for _, svc := range services {
			if err := db.Save(&svc).Error; err != nil {
				return fmt.Errorf("failed to seed service type: %w", err)
			}
		}

		cust1 := Customer{ID: SeedCustomerID, Name: "Alice Smith", Email: nil}
		cust2 := Customer{ID: SeedCustomer2ID, Name: "Bob Jones", Email: nil}
		db.Save(&cust1)
		db.Save(&cust2)

		veh1 := Vehicle{ID: SeedVehicle1ID, CustomerID: SeedCustomerID, RegistrationNumber: "B-AB-1234", Make: nil, Model: nil}
		veh2 := Vehicle{ID: SeedVehicle2ID, CustomerID: SeedCustomer2ID, RegistrationNumber: "B-CD-5678", Make: nil, Model: nil}
		db.Save(&veh1)
		db.Save(&veh2)

		// Resources
		resTech1 := Resource{ID: SeedTech1ID, DealershipID: SeedDealershipID, ResourceType: "TECHNICIAN", Status: "ACTIVE"}
		resTech2 := Resource{ID: SeedTech2ID, DealershipID: SeedDealershipID, ResourceType: "TECHNICIAN", Status: "ACTIVE"}
		resBay1 := Resource{ID: SeedBay1ID, DealershipID: SeedDealershipID, ResourceType: "SERVICE_BAY", Status: "ACTIVE"}
		resBay2 := Resource{ID: SeedBay2ID, DealershipID: SeedDealershipID, ResourceType: "SERVICE_BAY", Status: "ACTIVE"}

		db.Save(&resTech1)
		db.Save(&resTech2)
		db.Save(&resBay1)
		db.Save(&resBay2)

		tech1 := Technician{ResourceID: SeedTech1ID, Name: "John Mechanic"}
		tech2 := Technician{ResourceID: SeedTech2ID, Name: "Jane Expert"}
		db.Save(&tech1)
		db.Save(&tech2)

		bay1 := ServiceBay{ResourceID: SeedBay1ID, Name: "Bay 1", BayType: "GENERAL"}
		bay2 := ServiceBay{ResourceID: SeedBay2ID, Name: "Bay 2", BayType: "HEAVY"}
		db.Save(&bay1)
		db.Save(&bay2)

		// Qualifications
		q1 := TechnicianQualification{TechnicianID: SeedTech1ID, ServiceTypeID: SeedServiceTypeOilChangeID, ValidUntil: nil}
		q2 := TechnicianQualification{TechnicianID: SeedTech1ID, ServiceTypeID: SeedServiceTypeBrakeID, ValidUntil: nil}
		q3 := TechnicianQualification{TechnicianID: SeedTech2ID, ServiceTypeID: SeedServiceTypeMajorID, ValidUntil: nil}
		db.Save(&q1)
		db.Save(&q2)
		db.Save(&q3)

		// Bay service types
		bs1 := ServiceBayServiceType{ServiceBayID: SeedBay1ID, ServiceTypeID: SeedServiceTypeOilChangeID}
		bs2 := ServiceBayServiceType{ServiceBayID: SeedBay1ID, ServiceTypeID: SeedServiceTypeBrakeID}
		bs3 := ServiceBayServiceType{ServiceBayID: SeedBay2ID, ServiceTypeID: SeedServiceTypeMajorID}
		db.Save(&bs1)
		db.Save(&bs2)
		db.Save(&bs3)

		// Work schedules
		for _, techID := range []uuid.UUID{SeedTech1ID, SeedTech2ID} {
			for w := int16(1); w <= 5; w++ {
				ws := TechnicianWorkSchedule{
					ID:           uuid.New(),
					TechnicianID: techID,
					Weekday:      w,
					StartTime:    "08:00:00",
					EndTime:      "17:00:00",
				}
				db.Save(&ws)
			}
		}

		for _, bayID := range []uuid.UUID{SeedBay1ID, SeedBay2ID} {
			for w := int16(1); w <= 5; w++ {
				bws := ServiceBayWorkSchedule{
					ID:           uuid.New(),
					ServiceBayID: bayID,
					Weekday:      w,
					StartTime:    "08:00:00",
					EndTime:      "18:00:00",
				}
				db.Save(&bws)
			}
		}

		return nil
	})
}
