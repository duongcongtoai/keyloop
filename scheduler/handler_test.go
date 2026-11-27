package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
	"github.com/duongcongtoai/helper/db/test"
)

func setupTestServer(t *testing.T) (*httptest.Server, dbprovider.Provider) {
	ctx := context.Background()
	provider, err := test.NewTestDB(ctx)
	require.NoError(t, err)

	err = SeedData(ctx, provider)
	require.NoError(t, err)

	svc := NewService(provider, zerolog.Nop())
	handler := NewHandler(svc, zerolog.Nop())

	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)

	ts := httptest.NewServer(mux)
	t.Cleanup(func() {
		ts.Close()
	})

	return ts, provider
}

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

	// Compute a valid future slot (e.g. next Tuesday at 10:00 AM UTC)
	futureTime := getNextWeekdayAtHour(time.Now().UTC(), time.Tuesday, 10)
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
		assert.NotEmpty(t, availResp.TechnicianID)
		assert.NotEmpty(t, availResp.ServiceBayID)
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

		var appt Appointment
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&appt))
		assert.NotEqual(t, uuid.Nil, appt.ID)
		assert.Equal(t, SeedCustomerID, appt.CustomerID)
		assert.Equal(t, SeedVehicle1ID, appt.VehicleID)
		assert.NotEqual(t, uuid.Nil, appt.TechnicianID)
		assert.NotEqual(t, uuid.Nil, appt.ServiceBayID)
		assert.Equal(t, "CONFIRMED", appt.Status)

		createdAppointmentID = appt.ID.String()
	})

	t.Run("Scenario 5: Confirmed appointment verification", func(t *testing.T) {
		require.NotEmpty(t, createdAppointmentID)

		resp, err := client.Get(baseURL + "/appointments/" + createdAppointmentID)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var appt Appointment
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
		conflictTime := getNextWeekdayAtHour(time.Now().UTC(), time.Wednesday, 11)

		reqBody := CreateAppointmentRequest{
			DealershipID:  SeedDealershipID,
			CustomerID:    SeedCustomerID,
			VehicleID:     SeedVehicle1ID,
			ServiceTypeID: SeedServiceTypeOilChangeID,
			StartTime:     conflictTime,
		}
		bodyBytes, err := json.Marshal(reqBody)
		require.NoError(t, err)

		var wg sync.WaitGroup
		statusCodes := make([]int, 2)
		var mu sync.Mutex

		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				// Use a fresh client or new request reader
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

		// Exactly one should succeed with 201, one should fail with 409 Conflict (or 409 / conflict error)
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
		futureTimeMismatch := getNextWeekdayAtHour(time.Now().UTC(), time.Thursday, 14)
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

		// Outside operating hours: Sunday at 02:00 AM (operating hours are Mon-Fri or Sat/Sun closed/restricted)
		// Let's find next Sunday
		sundayTime := getNextWeekdayAtHour(time.Now().UTC(), time.Sunday, 2)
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

func getNextWeekdayAtHour(now time.Time, targetWeekday time.Weekday, hour int) time.Time {
	daysToAdd := (int(targetWeekday) - int(now.Weekday()) + 7) % 7
	if daysToAdd == 0 {
		daysToAdd = 7
	}
	t := now.AddDate(0, 0, daysToAdd)
	return time.Date(t.Year(), t.Month(), t.Day(), hour, 0, 0, 0, time.UTC)
}
