package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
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
	"github.com/duongcongtoai/helper/internal/seed"
	"github.com/duongcongtoai/helper/scheduler/model"
	"github.com/duongcongtoai/helper/scheduler/service"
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

	db := provider.GetDB(ctx)
	require.NoError(t, db.Unscoped().Where("1 = 1").Delete(&model.ResourceAllocation{}).Error)
	require.NoError(t, db.Unscoped().Where("1 = 1").Delete(&model.Appointment{}).Error)

	err = seed.SeedData(ctx, &provider)
	require.NoError(t, err)

	store := model.NewGormStore(&provider)
	svc := service.NewBooking(store)

	mux := NewMux(svc, zerolog.Nop())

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
		var dealerships []service.DealershipResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&dealerships))
		assert.NotEmpty(t, dealerships)

		resp2, err := client.Get(baseURL + "/service-types")
		require.NoError(t, err)
		defer resp2.Body.Close()
		assert.Equal(t, http.StatusOK, resp2.StatusCode)
		var serviceTypes []service.ServiceTypeResponse
		require.NoError(t, json.NewDecoder(resp2.Body).Decode(&serviceTypes))
		assert.NotEmpty(t, serviceTypes)
	})

	futureTime := getNextWeekdayAtHour(time.Now(), time.Tuesday, 10).Add(time.Duration(time.Now().Minute()%45) * time.Minute)
	startTimeStr := futureTime.Format(time.RFC3339)

	t.Run("Scenario 3: Real-time availability check", func(t *testing.T) {
		v := url.Values{}
		v.Set("dealershipId", seed.SeedDealershipID.String())
		v.Set("serviceTypeId", seed.SeedServiceTypeOilChangeID.String())
		v.Set("startTime", startTimeStr)
		availURL := fmt.Sprintf("%s/availability?%s", baseURL, v.Encode())
		resp, err := client.Get(availURL)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var availResp service.AvailabilityResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&availResp))
		assert.True(t, availResp.Available)
	})

	var createdAppointmentID string

	t.Run("Scenario 4: Resource-constrained appointment booking", func(t *testing.T) {
		reqBody := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     futureTime,
		}
		bodyBytes, err := json.Marshal(reqBody)
		require.NoError(t, err)

		resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bodyBytes))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		var appt service.AppointmentResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&appt))
		assert.NotEqual(t, uuid.Nil, appt.ID)
		assert.Equal(t, seed.SeedCustomerID, appt.CustomerID)
		assert.Equal(t, seed.SeedVehicle1ID, appt.VehicleID)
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

		var appt service.AppointmentResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&appt))
		assert.Equal(t, createdAppointmentID, appt.ID.String())
		assert.NotEqual(t, uuid.Nil, appt.Resources.TechnicianID)
		assert.NotEqual(t, uuid.Nil, appt.Resources.ServiceBayID)

		vList := url.Values{}
		vList.Set("customerId", seed.SeedCustomerID.String())
		respList, err := client.Get(baseURL + "/appointments?" + vList.Encode())
		require.NoError(t, err)
		defer respList.Body.Close()
		assert.Equal(t, http.StatusOK, respList.StatusCode)

		var appts []service.AppointmentResponse
		require.NoError(t, json.NewDecoder(respList.Body).Decode(&appts))
		assert.NotEmpty(t, appts)

		foundListed := false
		for _, listed := range appts {
			if listed.ID.String() == createdAppointmentID {
				foundListed = true
				assert.Equal(t, appt.Resources.TechnicianID, listed.Resources.TechnicianID)
				assert.Equal(t, appt.Resources.ServiceBayID, listed.Resources.ServiceBayID)
				assert.NotEqual(t, uuid.Nil, listed.Resources.TechnicianID)
				assert.NotEqual(t, uuid.Nil, listed.Resources.ServiceBayID)
			}
		}
		assert.True(t, foundListed, "created appointment should be present in listed appointments")
	})

	t.Run("Scenario 6: Double-booking conflict prevention", func(t *testing.T) {
		conflictTime := getNextWeekdayAtHour(time.Now(), time.Wednesday, 11)

		reqBody := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     conflictTime,
		}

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
		futureTimeMismatch := getNextWeekdayAtHour(time.Now(), time.Thursday, 14)
		reqBodyMismatch := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle2ID, // belongs to Customer2
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     futureTimeMismatch,
		}
		bBytes, _ := json.Marshal(reqBodyMismatch)
		resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bBytes))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)

		sundayTime := getNextWeekdayAtHour(time.Now(), time.Sunday, 2)
		reqBodyOutside := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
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

		req, err := http.NewRequest(http.MethodPost, baseURL+"/appointments/"+createdAppointmentID+"/cancel", nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusNoContent, resp.StatusCode)

		reqBody := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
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

// TestEmptyListAndCancelContract pins the four wire-level behaviours that survive
// the migration off the plain net/http handler and must keep holding regardless
// of which router serves them: an empty list serialises as [] and never null, an
// empty optional filter is ignored rather than rejected, cancellation answers 204
// with no body and no content type, and re-cancelling an already-cancelled
// appointment is idempotent and answers that same 204; 404 is reserved for an
// unknown id.
func TestEmptyListAndCancelContract(t *testing.T) {
	ts, _ := setupTestServer(t)
	client := ts.Client()
	baseURL := ts.URL

	t.Run("an empty list serialises as [] and never null", func(t *testing.T) {
		resp, err := client.Get(baseURL + "/appointments?customerId=" + uuid.NewString())
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))

		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, "[]", strings.TrimSpace(string(raw)), "body must be an empty JSON array")
	})

	t.Run("an empty optional filter is not applied", func(t *testing.T) {
		resp, err := client.Get(baseURL + "/appointments?customerId=&dealershipId=&status=")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	// Technicians and service bays only work Monday to Friday, so the slot has to
	// land on a weekday or the create answers 409.
	reqBody := service.CreateAppointmentRequest{
		DealershipID:  seed.SeedDealershipID,
		CustomerID:    seed.SeedCustomerID,
		VehicleID:     seed.SeedVehicle1ID,
		ServiceTypeID: seed.SeedServiceTypeOilChangeID,
		StartTime:     getNextWeekdayAtHour(time.Now(), time.Tuesday, 15),
	}
	reqBytes, err := json.Marshal(reqBody)
	require.NoError(t, err)

	resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(reqBytes))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	var appt service.AppointmentResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&appt))
	require.NotEqual(t, uuid.Nil, appt.ID)

	// cancel issues one cancel request with the given verb and returns the
	// response so each subtest can assert on its own status and body.
	cancel := func(t *testing.T, method string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, baseURL+"/appointments/"+appt.ID.String()+"/cancel", nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}

	t.Run("cancel answers 204 with no body and no content type", func(t *testing.T) {
		resp := cancel(t, http.MethodPatch)

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Empty(t, body, "a 204 response must carry no body")
		assert.Empty(t, resp.Header.Get("Content-Type"), "a 204 response declares no content type")
	})

	// Cancellation is idempotent, so re-cancelling answers 204 exactly like the
	// first cancel: no body and no content type. store.CancelAppointment guards
	// its UPDATE only on the id, never on "status != 'CANCELLED'", so the second
	// call still affects the row and reports no error. 404 stays reserved for an
	// unknown id. That is domain behaviour reached through the same service method
	// the deleted net/http handler called, not a routing artifact of Huma, so it
	// must survive the migration untouched. The POST alias shares the PATCH
	// handler.
	t.Run("re-cancel is idempotent and answers 204", func(t *testing.T) {
		resp := cancel(t, http.MethodPost)

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Empty(t, body, "a 204 response must carry no body")
		assert.Empty(t, resp.Header.Get("Content-Type"), "a 204 response declares no content type")
	})
}

// TestCreateAppointmentHumaContract asserts the approved error contract for the
// Huma-owned POST /appointments route: valid creates answer 201 with the
// legacy body keys, validation failures answer 400 with Huma's
// application/problem+json model (never {"error": ...}), business-rule
// rejections keep 422 with the legacy {"error": "..."} body, and the served
// OpenAPI document lists the Huma routes.
func TestCreateAppointmentHumaContract(t *testing.T) {
	ts, _ := setupTestServer(t)
	client := ts.Client()
	baseURL := ts.URL

	newValidRequest := func(weekday time.Weekday, hour int) service.CreateAppointmentRequest {
		return service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     getNextWeekdayAtHour(time.Now(), weekday, hour),
		}
	}

	t.Run("valid create answers 201 with the legacy body keys", func(t *testing.T) {
		reqBytes, err := json.Marshal(newValidRequest(time.Tuesday, 10))
		require.NoError(t, err)

		resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(reqBytes))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		assert.Equal(t,
			map[string]any{
				"id": nil, "status": nil, "customerId": nil, "vehicleId": nil,
				"dealershipId": nil, "serviceTypeId": nil, "startTime": nil,
				"endTime": nil, "durationMinutes": nil, "resources": nil, "createdAt": nil,
			},
			keySkeleton(body),
			"response body must expose exactly the legacy key set")
		assert.NotContains(t, body, "$schema", "cfg.CreateHooks = nil keeps $schema out of the body")
		assert.Equal(t, "CONFIRMED", body["status"])
	})

	t.Run("unknown body field answers 400 problem+json with errors", func(t *testing.T) {
		reqBytes, err := json.Marshal(newValidRequest(time.Tuesday, 11))
		require.NoError(t, err)
		// Append an unknown property before the closing brace.
		reqBytes = append(reqBytes[:len(reqBytes)-1], []byte(`,"extra":true}`)...)

		resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(reqBytes))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		assert.Equal(t, "application/problem+json", resp.Header.Get("Content-Type"))

		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		details, ok := body["errors"].([]any)
		require.True(t, ok, "problem+json body must carry an errors array, got %v", body)
		assert.NotEmpty(t, details)
		assert.NotContains(t, body, "error", "validation failures must not use the legacy body")
		assert.Equal(t, float64(http.StatusBadRequest), body["status"])
		assert.Equal(t, "Bad Request", body["title"])
	})

	t.Run("malformed uuid body string answers 400", func(t *testing.T) {
		body := fmt.Sprintf(
			`{"customerId":"not-a-uuid","vehicleId":"%s","dealershipId":"%s","serviceTypeId":"%s","startTime":"%s"}`,
			seed.SeedVehicle1ID, seed.SeedDealershipID, seed.SeedServiceTypeOilChangeID,
			getNextWeekdayAtHour(time.Now(), time.Tuesday, 12).Format(time.RFC3339))

		resp, err := client.Post(baseURL+"/appointments", "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		assert.Equal(t, "application/problem+json", resp.Header.Get("Content-Type"))
	})

	t.Run("business rule rejection answers 422 legacy json", func(t *testing.T) {
		mismatch := newValidRequest(time.Thursday, 14)
		mismatch.VehicleID = seed.SeedVehicle2ID // belongs to seed.SeedCustomer2
		reqBytes, err := json.Marshal(mismatch)
		require.NoError(t, err)

		resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(reqBytes))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode,
			"the NewError override must not rewrite domain-returned 422s")
		assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))

		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		require.Contains(t, body, "error")
		assert.Contains(t, body["error"], "vehicle does not belong to customer")
		assert.NotContains(t, body, "title", "domain errors must not use the problem+json model")
	})

	t.Run("openapi document lists Huma routes", func(t *testing.T) {
		resp, err := client.Get(baseURL + "/openapi.json")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var doc map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&doc))

		paths, ok := doc["paths"].(map[string]any)
		require.True(t, ok, "document must contain a paths object")
		assert.Contains(t, paths, "/appointments")
		assert.Contains(t, paths, "/health")

		appointmentOps, ok := paths["/appointments"].(map[string]any)
		require.True(t, ok)
		createOp, ok := appointmentOps["post"].(map[string]any)
		require.True(t, ok, "POST /appointments must be registered in the document")
		responses, ok := createOp["responses"].(map[string]any)
		require.True(t, ok)
		assert.Contains(t, responses, "201")
	})
}

// keySkeleton maps every key of body to nil so key-set comparisons fail with a
// readable diff instead of comparing response values.
func keySkeleton(body map[string]any) map[string]any {
	skeleton := make(map[string]any, len(body))
	for k := range body {
		skeleton[k] = nil
	}
	return skeleton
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
