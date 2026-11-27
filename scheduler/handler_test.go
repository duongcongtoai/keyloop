package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
	"github.com/duongcongtoai/helper/db/migrate"
	dbtest "github.com/duongcongtoai/helper/db/test"
)

// setupTestServer initializes the database, applies migrations, seeds data, and sets up the test HTTP server.
func setupTestServer(t *testing.T) (*httptest.Server, dbprovider.GormDB) {
	ctx := context.Background()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		dsn = dbtest.GetDatabaseURL()
	}

	gormDB, err := gormio.Open(postgres.Open(dsn), &gormio.Config{
		Logger: dbprovider.NewLogger(zerolog.Nop()),
	})
	require.NoError(t, err)

	sqlDB, err := gormDB.DB()
	require.NoError(t, err)

	err = migrate.Up(ctx, sqlDB)
	require.NoError(t, err)

	provider := dbprovider.New(gormDB)

	err = SeedData(ctx, &provider)
	require.NoError(t, err)

	store := NewGormStore(&provider)
	svc := NewService(store)
	handler := NewHandler(svc, zerolog.Nop())

	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)

	ts := httptest.NewServer(mux)
	t.Cleanup(func() {
		ts.Close()
	})

	return ts, provider
}

// TestHarnessScenarios runs the integration scenario test suite for the scheduler service.
func TestHarnessScenarios(t *testing.T) {
	ts, _ := setupTestServer(t)
	client := ts.Client()
	baseURL := ts.URL

	t.Run("Scenario 1: Health check", func(t *testing.T) {
		resp, err := client.Get(baseURL + "/health")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var result map[string]string
		err = json.NewDecoder(resp.Body).Decode(&result)
		require.NoError(t, err)
		assert.Equal(t, "ok", result["status"])
	})

	t.Run("Scenario 2: Master data retrieval", func(t *testing.T) {
		resp, err := client.Get(baseURL + "/dealerships")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		var dealerships []Dealership
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&dealerships))
		assert.NotEmpty(t, dealerships)

		resp2, err := client.Get(baseURL + "/service-types")
		require.NoError(t, err)
		defer resp2.Body.Close()
		assert.Equal(t, http.StatusOK, resp2.StatusCode)
		var serviceTypes []ServiceType
		require.NoError(t, json.NewDecoder(resp2.Body).Decode(&serviceTypes))
		assert.NotEmpty(t, serviceTypes)
	})

	// Compute a valid future slot (e.g. next Tuesday at 10:00 AM Berlin time)
	futureTime := getNextWeekdayAtHour(time.Now(), time.Tuesday, 10)
	startTimeStr := futureTime.Format(time.RFC3339)

	t.Run("Scenario 3: Real-time availability check", func(t *testing.T) {
		url := fmt.Sprintf("%s/availability?dealershipId=%s&serviceTypeId=%s&startTime=%s",
			baseURL, SeedDealershipID, SeedServiceTypeOilChangeID, startTimeStr)
		resp, err := client.Get(url)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var availResp AvailabilityResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&availResp))
		assert.True(t, availResp.Available)
		assert.NotEmpty(t, availResp.CandidateTechnicians)
		assert.NotEmpty(t, availResp.CandidateServiceBays)
	})

	var createdAppointmentID string

	t.Run("Scenario 4: Resource-constrained appointment booking", func(t *testing.T) {
		reqBody := CreateAppointmentRequest{
			DealershipID:  SeedDealershipID,
			CustomerID:    SeedCustomerID,
			VehicleID:     SeedVehicle1ID,
			ServiceTypeID: SeedServiceTypeOilChangeID,
			StartTime:     futureTime,
		}
		bodyBytes, err := json.Marshal(reqBody)
		require.NoError(t, err)

		resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bodyBytes))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		var appt AppointmentResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&appt))
		assert.NotEqual(t, uuid.Nil, appt.ID)
		assert.Equal(t, SeedCustomerID, appt.CustomerID)
		assert.Equal(t, SeedVehicle1ID, appt.VehicleID)
		assert.NotEqual(t, uuid.Nil, appt.Resources.TechnicianID)
		assert.NotEqual(t, uuid.Nil, appt.Resources.ServiceBayID)
		assert.Equal(t, "CONFIRMED", appt.Status)

		createdAppointmentID = appt.ID.String()
	})

	t.Run("Scenario 5: Confirmed appointment verification", func(t *testing.T) {
		require.NotEmpty(t, createdAppointmentID)

		resp, err := client.Get(baseURL + "/appointments/" + createdAppointmentID)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var appt AppointmentResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&appt))
		assert.Equal(t, createdAppointmentID, appt.ID.String())

		respList, err := client.Get(baseURL + "/appointments?customerId=" + SeedCustomerID.String())
		require.NoError(t, err)
		defer respList.Body.Close()
		assert.Equal(t, http.StatusOK, respList.StatusCode)

		var appts []Appointment
		require.NoError(t, json.NewDecoder(respList.Body).Decode(&appts))
		assert.NotEmpty(t, appts)
	})

	t.Run("Scenario 6: Double-booking conflict prevention", func(t *testing.T) {
		// Book another future slot to test concurrent booking on exact same slot
		conflictTime := getNextWeekdayAtHour(time.Now(), time.Wednesday, 11)

		reqBody := CreateAppointmentRequest{
			DealershipID:  SeedDealershipID,
			CustomerID:    SeedCustomerID,
			VehicleID:     SeedVehicle1ID,
			ServiceTypeID: SeedServiceTypeOilChangeID,
			StartTime:     conflictTime,
		}
		_, err := json.Marshal(reqBody)
		require.NoError(t, err)

		var wg sync.WaitGroup
		statusCodes := make([]int, 2)
		var mu sync.Mutex

		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				reqBytes, _ := json.Marshal(reqBody)
				resp, err := http.Post(baseURL+"/appointments", "application/json", bytes.NewReader(reqBytes))
				if err != nil {
					return
				}
				defer resp.Body.Close()
				mu.Lock()
				statusCodes[idx] = resp.StatusCode
				mu.Unlock()
			}(i)
		}
		wg.Wait()

		successCount := 0
		conflictCount := 0
		for _, code := range statusCodes {
			if code == http.StatusCreated {
				successCount++
			} else if code == http.StatusConflict {
				conflictCount++
			}
		}
		assert.Equal(t, 1, successCount, "exactly one request should succeed, got status codes: %v", statusCodes)
		assert.Equal(t, 1, conflictCount, "exactly one request should conflict, got status codes: %v", statusCodes)
	})

	t.Run("Scenario 7: Business rule enforcement", func(t *testing.T) {
		// Mismatch: Vehicle2 belongs to Customer2, but we pass CustomerID (SeedCustomerID)
		futureTimeMismatch := getNextWeekdayAtHour(time.Now(), time.Thursday, 14)
		reqBodyMismatch := CreateAppointmentRequest{
			DealershipID:  SeedDealershipID,
			CustomerID:    SeedCustomerID,
			VehicleID:     SeedVehicle2ID, // belongs to Customer2
			ServiceTypeID: SeedServiceTypeOilChangeID,
			StartTime:     futureTimeMismatch,
		}
		bBytes, _ := json.Marshal(reqBodyMismatch)
		resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bBytes))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)

		// Outside operating hours: Sunday at 02:00 AM
		sundayTime := getNextWeekdayAtHour(time.Now(), time.Sunday, 2)
		reqBodyOutside := CreateAppointmentRequest{
			DealershipID:  SeedDealershipID,
			CustomerID:    SeedCustomerID,
			VehicleID:     SeedVehicle1ID,
			ServiceTypeID: SeedServiceTypeOilChangeID,
			StartTime:     sundayTime,
		}
		bBytes2, _ := json.Marshal(reqBodyOutside)
		resp2, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bBytes2))
		require.NoError(t, err)
		defer resp2.Body.Close()
		assert.Equal(t, http.StatusUnprocessableEntity, resp2.StatusCode)
	})

	t.Run("Scenario 8: Cancellation and resource release", func(t *testing.T) {
		require.NotEmpty(t, createdAppointmentID)

		// Cancel appointment
		req, err := http.NewRequest(http.MethodPost, baseURL+"/appointments/"+createdAppointmentID+"/cancel", nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusNoContent, resp.StatusCode)

		// Re-book the exact same slot (same time, same vehicle, same dealership)
		reqBody := CreateAppointmentRequest{
			DealershipID:  SeedDealershipID,
			CustomerID:    SeedCustomerID,
			VehicleID:     SeedVehicle1ID,
			ServiceTypeID: SeedServiceTypeOilChangeID,
			StartTime:     futureTime,
		}
		bodyBytes, err := json.Marshal(reqBody)
		require.NoError(t, err)

		resp2, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bodyBytes))
		require.NoError(t, err)
		defer resp2.Body.Close()
		assert.Equal(t, http.StatusCreated, resp2.StatusCode, "should be able to re-book after cancellation because resources are released")
	})
}

// getNextWeekdayAtHour returns the next occurrence of targetWeekday at the given hour in Europe/Berlin timezone.
func getNextWeekdayAtHour(now time.Time, targetWeekday time.Weekday, hour int) time.Time {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		loc = time.UTC
	}
	localNow := now.In(loc)
	daysToAdd := (int(targetWeekday) - int(localNow.Weekday()) + 7) % 7
	if daysToAdd == 0 {
		daysToAdd = 7
	}
	targetDate := localNow.AddDate(0, 0, daysToAdd)
	return time.Date(targetDate.Year(), targetDate.Month(), targetDate.Day(), hour, 0, 0, 0, loc)
}
