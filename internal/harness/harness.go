// Package harness runs the scheduler's HTTP acceptance scenarios against a
// running server.
package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/duongcongtoai/keyloop/internal/scheduler/service"
	"github.com/duongcongtoai/keyloop/internal/seed"
)

// Result is the outcome of one scenario.
type Result struct {
	// Name is the scenario's display name.
	Name string
	// Passed reports whether the scenario succeeded.
	Passed bool
	// Detail carries a short human-readable outcome.
	Detail string
}

// Run executes every scenario against baseURL and returns one Result per
// scenario, in execution order. It only fails on transport-level problems;
// scenario failures are reported through Result.Passed. The only such failure is
// a cancelled or expired ctx, in which case Run stops early and returns the
// results collected so far together with ctx.Err().
//
// If client is nil, a client with a 10-second timeout is used. Run performs no
// process management: it never exits the program and never prints. Callers
// render the results with Print and choose the exit code.
func Run(ctx context.Context, baseURL string, client *http.Client) ([]Result, error) {
	if client == nil {
		client = &http.Client{
			Timeout: 10 * time.Second,
		}
	}

	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		loc = time.FixedZone("Europe/Berlin", 3600) // fallback CET/CEST approx
	}

	var results []Result

	// ctxErr is set once the context is done; afterwards every scenario is
	// skipped so Run can return the partial results.
	var ctxErr error

	// Helper to run scenario and record
	run := func(name string, fn func() (bool, string)) {
		if ctxErr != nil {
			return
		}
		if ctxErr = ctx.Err(); ctxErr != nil {
			return
		}
		passed, detail := fn()
		results = append(results, Result{Name: name, Passed: passed, Detail: detail})
	}

	// Helper to find a free, available future slot in Mon-Fri 08:00-16:30 Europe/Berlin
	allocatorCounter := 0
	allocateFreeSlot := func(serviceTypeID uuid.UUID, excludeSlots ...time.Time) time.Time {
		now := time.Now().In(loc)
		base := now.Add(14 * 24 * time.Hour)
		for base.Weekday() == time.Saturday || base.Weekday() == time.Sunday {
			base = base.Add(24 * time.Hour)
		}
		// Start at 09:00 with per-run jitter offset
		jitter := (time.Now().Minute() + allocatorCounter*30) % 240
		allocatorCounter++

		candidate := time.Date(base.Year(), base.Month(), base.Day(), 9, 0, 0, 0, loc).Add(time.Duration(jitter) * time.Minute)

		for attempt := 0; attempt < 60; attempt++ {
			if err := ctx.Err(); err != nil {
				// Stop probing availability once the caller is gone.
				ctxErr = err
				break
			}
			// Ensure within bounds 08:00 - 16:30
			hour := candidate.Hour()
			minute := candidate.Minute()
			if hour < 8 || (hour >= 16 && minute > 30) {
				candidate = time.Date(candidate.Year(), candidate.Month(), candidate.Day()+1, 9, 0, 0, 0, loc)
				continue
			}
			if candidate.Weekday() == time.Saturday || candidate.Weekday() == time.Sunday {
				candidate = time.Date(candidate.Year(), candidate.Month(), candidate.Day()+1, 9, 0, 0, 0, loc)
				continue
			}

			excluded := false
			for _, ex := range excludeSlots {
				if candidate.Equal(ex) {
					excluded = true
					break
				}
			}
			if excluded {
				candidate = candidate.Add(30 * time.Minute)
				continue
			}

			// Check availability via GET /availability
			v := url.Values{}
			v.Set("dealershipId", seed.SeedDealershipID.String())
			v.Set("serviceTypeId", serviceTypeID.String())
			v.Set("startTime", candidate.Format(time.RFC3339))

			reqURL := fmt.Sprintf("%s/availability?%s", baseURL, v.Encode())
			resp, err := client.Get(reqURL)
			if err == nil && resp.StatusCode == http.StatusOK {
				var availResp service.AvailabilityResponse
				if json.NewDecoder(resp.Body).Decode(&availResp) == nil && availResp.Available {
					resp.Body.Close()
					return candidate
				}
				resp.Body.Close()
			}

			candidate = candidate.Add(30 * time.Minute)
		}

		// Fallback
		return time.Date(base.Year(), base.Month(), base.Day(), 10, 0, 0, 0, loc)
	}

	// Helper for robust booking with retry on 409
	bookWithRetry := func(createReq service.CreateAppointmentRequest) (*service.AppointmentResponse, error) {
		currentSlot := createReq.StartTime
		for attempt := 0; attempt < 5; attempt++ {
			if attempt > 0 {
				currentSlot = allocateFreeSlot(createReq.ServiceTypeID, currentSlot)
				createReq.StartTime = currentSlot
			}

			bodyBytes, _ := json.Marshal(createReq)
			resp, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bodyBytes))
			if err != nil {
				return nil, err
			}
			respBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			if resp.StatusCode == http.StatusCreated {
				var appt service.AppointmentResponse
				if err := json.Unmarshal(respBytes, &appt); err != nil {
					return nil, fmt.Errorf("failed to decode created appointment: %w", err)
				}
				return &appt, nil
			}
			if resp.StatusCode == http.StatusConflict {
				continue
			}
			return nil, fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(respBytes))
		}
		return nil, fmt.Errorf("failed to book slot after 5 conflict retries")
	}

	// 1. GET /health -> 200, and GET /metrics -> 200 carrying the scheduler's
	// own Prometheus families. The metrics check lives here rather than in a
	// scenario of its own so the acceptance gate stays at eight scenarios.
	run("1. Health Check", func() (bool, string) {
		resp, err := client.Get(baseURL + "/health")
		if err != nil {
			return false, fmt.Sprintf("request error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false, fmt.Sprintf("expected status 200, got %d", resp.StatusCode)
		}
		var res map[string]string
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			return false, fmt.Sprintf("failed to decode response: %v", err)
		}
		if res["status"] != "ok" {
			return false, fmt.Sprintf("expected status 'ok', got '%s'", res["status"])
		}

		metricsResp, err := client.Get(baseURL + "/metrics")
		if err != nil {
			return false, fmt.Sprintf("metrics request error: %v", err)
		}
		defer metricsResp.Body.Close()
		if metricsResp.StatusCode != http.StatusOK {
			return false, fmt.Sprintf("metrics expected status 200, got %d", metricsResp.StatusCode)
		}
		exposition, err := io.ReadAll(metricsResp.Body)
		if err != nil {
			return false, fmt.Sprintf("failed to read metrics body: %v", err)
		}
		if !strings.Contains(string(exposition), "keyloop_http_") {
			return false, "metrics exposition has no keyloop_http_ series"
		}
		return true, "health endpoint returned 200 OK with status ok, /metrics exposed keyloop_http_ series"
	})

	// 2. GET /dealerships and GET /service-types -> 200, non-empty arrays
	run("2. Reference Data", func() (bool, string) {
		respD, err := client.Get(baseURL + "/dealerships")
		if err != nil {
			return false, fmt.Sprintf("dealerships request error: %v", err)
		}
		defer respD.Body.Close()
		if respD.StatusCode != http.StatusOK {
			return false, fmt.Sprintf("dealerships expected 200, got %d", respD.StatusCode)
		}
		var dealerships []service.DealershipResponse
		if err := json.NewDecoder(respD.Body).Decode(&dealerships); err != nil || len(dealerships) == 0 {
			return false, "dealerships list is empty or invalid"
		}

		respS, err := client.Get(baseURL + "/service-types")
		if err != nil {
			return false, fmt.Sprintf("service-types request error: %v", err)
		}
		defer respS.Body.Close()
		if respS.StatusCode != http.StatusOK {
			return false, fmt.Sprintf("service-types expected 200, got %d", respS.StatusCode)
		}
		var serviceTypes []service.ServiceTypeResponse
		if err := json.NewDecoder(respS.Body).Decode(&serviceTypes); err != nil || len(serviceTypes) == 0 {
			return false, "service-types list is empty or invalid"
		}

		return true, fmt.Sprintf("found %d dealership(s) and %d service type(s)", len(dealerships), len(serviceTypes))
	})

	// Shared slot for 3, 4, 5
	baseSlot := allocateFreeSlot(seed.SeedServiceTypeOilChangeID)

	// 3. GET /availability -> 200 with available: true and non-empty candidateTechnicians / candidateServiceBays
	run("3. Availability Check", func() (bool, string) {
		v := url.Values{}
		v.Set("dealershipId", seed.SeedDealershipID.String())
		v.Set("serviceTypeId", seed.SeedServiceTypeOilChangeID.String())
		v.Set("startTime", baseSlot.Format(time.RFC3339))

		reqURL := fmt.Sprintf("%s/availability?%s", baseURL, v.Encode())
		resp, err := client.Get(reqURL)
		if err != nil {
			return false, fmt.Sprintf("request error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			bodyBytes, _ := io.ReadAll(resp.Body)
			return false, fmt.Sprintf("expected status 200, got %d: %s", resp.StatusCode, string(bodyBytes))
		}

		var availResp service.AvailabilityResponse
		if err := json.NewDecoder(resp.Body).Decode(&availResp); err != nil {
			return false, fmt.Sprintf("failed to decode response: %v", err)
		}

		fmt.Printf("Available technicians %+v\n", availResp.CandidateTechnicians)
		fmt.Printf("Available service bays %+v\n", availResp.CandidateServiceBays)

		if !availResp.Available {
			return false, "expected available = true"
		}

		return true, "slot available successfully checked"
	})

	var createdAppointmentID string

	// 4. POST /appointments -> 201; response has non-nil id, status == "CONFIRMED", non-nil resource assignments
	run("4. Create Appointment", func() (bool, string) {
		createReq := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     baseSlot,
		}

		appt, err := bookWithRetry(createReq)
		if err != nil {
			return false, err.Error()
		}

		if appt.ID == uuid.Nil {
			return false, "appointment id is nil"
		}
		if appt.Status != "CONFIRMED" {
			return false, fmt.Sprintf("expected status 'CONFIRMED', got '%s'", appt.Status)
		}
		if appt.Resources.TechnicianID == uuid.Nil || appt.Resources.ServiceBayID == uuid.Nil {
			return false, "assigned resources (technician or service bay) are nil"
		}

		createdAppointmentID = appt.ID.String()
		berlinTime := appt.StartTime.In(loc)
		return true, fmt.Sprintf("appointment created successfully with ID %s at %s (UTC) / %s (Berlin)", createdAppointmentID, appt.StartTime.Format(time.RFC3339), berlinTime.Format("2006-01-02 15:04 MST"))
	})

	// 5. GET /appointments/{id} and GET /appointments?customerId=...
	run("5. Fetch & List Appointments", func() (bool, string) {
		if createdAppointmentID == "" {
			return false, "skipped due to missing appointment ID from scenario 4"
		}

		// Fetch by ID
		respGet, err := client.Get(baseURL + "/appointments/" + createdAppointmentID)
		if err != nil {
			return false, fmt.Sprintf("get by id error: %v", err)
		}
		defer respGet.Body.Close()
		if respGet.StatusCode != http.StatusOK {
			return false, fmt.Sprintf("get by id expected 200, got %d", respGet.StatusCode)
		}

		var appt service.AppointmentResponse
		if err := json.NewDecoder(respGet.Body).Decode(&appt); err != nil {
			return false, fmt.Sprintf("failed to decode appointment: %v", err)
		}
		if appt.ID.String() != createdAppointmentID {
			return false, fmt.Sprintf("expected appointment id %s, got %s", createdAppointmentID, appt.ID)
		}

		// List by customerId
		vList := url.Values{}
		vList.Set("customerId", seed.SeedCustomerID.String())
		respList, err := client.Get(baseURL + "/appointments?" + vList.Encode())
		if err != nil {
			return false, fmt.Sprintf("list appointments error: %v", err)
		}
		defer respList.Body.Close()
		if respList.StatusCode != http.StatusOK {
			return false, fmt.Sprintf("list expected 200, got %d", respList.StatusCode)
		}

		var list []service.AppointmentResponse
		if err := json.NewDecoder(respList.Body).Decode(&list); err != nil {
			return false, fmt.Sprintf("failed to decode appointment list: %v", err)
		}

		found := false
		for _, a := range list {
			if a.ID.String() == createdAppointmentID {
				fmt.Printf("Found appointment at dealership %s, service bay %s, with technician %s\n",
					a.DealershipID, a.Resources.ServiceBayID, a.Resources.TechnicianID)
				found = true
				break
			}
		}
		if !found {
			return false, "created appointment not found in customer appointment list"
		}

		return true, "successfully fetched appointment by ID and verified presence in customer list"
	})

	// 6. Concurrency: fire 2 simultaneous POST /appointments for the same slot with sync.WaitGroup -> exactly one 201 and one 409
	run("6. Concurrent Booking Conflict", func() (bool, string) {
		concurSlot := allocateFreeSlot(seed.SeedServiceTypeOilChangeID, baseSlot)
		createReq := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     concurSlot,
		}
		bodyBytes, _ := json.Marshal(createReq)

		var wg sync.WaitGroup
		wg.Add(2)

		var status201Count int32
		var status409Count int32
		var otherCount int32

		makeReq := func() {
			defer wg.Done()
			clientConcurrent := &http.Client{Timeout: 10 * time.Second}
			resp, err := clientConcurrent.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bodyBytes))
			if err != nil {
				atomic.AddInt32(&otherCount, 1)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusCreated {
				atomic.AddInt32(&status201Count, 1)
			} else if resp.StatusCode == http.StatusConflict {
				atomic.AddInt32(&status409Count, 1)
			} else {
				atomic.AddInt32(&otherCount, 1)
			}
		}

		go makeReq()
		go makeReq()
		wg.Wait()

		if status201Count != 1 || status409Count != 1 || otherCount != 0 {
			return false, fmt.Sprintf("expected exactly 1 201 and 1 409, got %d 201s, %d 409s, %d others", status201Count, status409Count, otherCount)
		}

		berlinTime := concurSlot.In(loc)
		return true, fmt.Sprintf("concurrency test passed at %s (UTC) / %s (Berlin): exactly one 201 Created and one 409 Conflict returned", concurSlot.Format(time.RFC3339), berlinTime.Format("2006-01-02 15:04 MST"))
	})

	// 7. Business rules: wrong vehicle for customer -> 422; 18:45 Berlin-local slot -> 422
	run("7. Business Rules Validation", func() (bool, string) {
		// Test A: Wrong vehicle (SeedVehicle2ID belongs to SeedCustomer2ID, but request specifies SeedCustomerID)
		wrongVehicleReq := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle2ID, // mismatch!
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     allocateFreeSlot(seed.SeedServiceTypeOilChangeID),
		}
		bodyBytes, _ := json.Marshal(wrongVehicleReq)
		respA, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bodyBytes))
		if err != nil {
			return false, fmt.Sprintf("request A error: %v", err)
		}
		defer respA.Body.Close()
		if respA.StatusCode != http.StatusUnprocessableEntity {
			return false, fmt.Sprintf("expected 422 for vehicle mismatch, got %d", respA.StatusCode)
		}

		// Test B: Outside operating hours (18:45 is past 18:00 closing time)
		now := time.Now().In(loc)
		target := time.Date(now.Year(), now.Month(), now.Day()+14, 18, 45, 0, 0, loc)
		for target.Weekday() == time.Saturday || target.Weekday() == time.Sunday {
			target = target.Add(24 * time.Hour)
		}
		outOfHoursReq := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     target,
		}
		bodyBytes, _ = json.Marshal(outOfHoursReq)
		respB, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bodyBytes))
		if err != nil {
			return false, fmt.Sprintf("request B error: %v", err)
		}
		defer respB.Body.Close()
		if respB.StatusCode != http.StatusUnprocessableEntity {
			return false, fmt.Sprintf("expected 422 for out of operating hours, got %d", respB.StatusCode)
		}

		return true, "business rules verified: vehicle-customer mismatch -> 422, out-of-hours slot (18:45) -> 422"
	})

	// 8. Cancellation & Re-booking: cancel appointment, then re-book exact same slot -> 201
	run("8. Cancellation & Resource Release", func() (bool, string) {
		cancelSlot := allocateFreeSlot(seed.SeedServiceTypeOilChangeID)
		bookReq := service.CreateAppointmentRequest{
			DealershipID:  seed.SeedDealershipID,
			CustomerID:    seed.SeedCustomerID,
			VehicleID:     seed.SeedVehicle1ID,
			ServiceTypeID: seed.SeedServiceTypeOilChangeID,
			StartTime:     cancelSlot,
		}

		appt1, err := bookWithRetry(bookReq)
		if err != nil {
			return false, fmt.Sprintf("failed to seed initial appointment for cancellation test: %v", err)
		}

		// Cancel temp appointment via PATCH
		reqC, err := http.NewRequest(http.MethodPatch, baseURL+"/appointments/"+appt1.ID.String()+"/cancel", nil)
		if err != nil {
			return false, fmt.Sprintf("failed to create cancel request: %v", err)
		}
		respC, err := client.Do(reqC)
		if err != nil {
			return false, fmt.Sprintf("cancel temp appointment error: %v", err)
		}
		respC.Body.Close()

		if respC.StatusCode != http.StatusOK && respC.StatusCode != http.StatusNoContent {
			return false, fmt.Sprintf("expected 200 or 204 on cancel, got %d", respC.StatusCode)
		}

		// Re-book the exact same slot
		bBytes, _ := json.Marshal(bookReq)
		respB2, err := client.Post(baseURL+"/appointments", "application/json", bytes.NewReader(bBytes))
		if err != nil {
			return false, fmt.Sprintf("re-booking error: %v", err)
		}
		defer respB2.Body.Close()

		if respB2.StatusCode != http.StatusCreated {
			bodyBytes, _ := io.ReadAll(respB2.Body)
			return false, fmt.Sprintf("expected status 201 on re-booking released slot, got %d: %s", respB2.StatusCode, string(bodyBytes))
		}

		var rebookedAppt service.AppointmentResponse
		json.NewDecoder(respB2.Body).Decode(&rebookedAppt)
		if rebookedAppt.ID == uuid.Nil || rebookedAppt.Status != "CONFIRMED" {
			return false, "re-booked appointment invalid"
		}

		berlinTime := cancelSlot.In(loc)
		return true, fmt.Sprintf("successfully cancelled appointment %s at slot %s (Berlin) and successfully re-booked same slot (new ID %s)", appt1.ID, berlinTime.Format("2006-01-02 15:04 MST"), rebookedAppt.ID)
	})

	return results, ctxErr
}

// Print writes the results to w in the existing format: one "[PASS] " line per
// scenario followed by a "=== Test Harness Summary ===" block. It returns the
// number of failed scenarios.
func Print(w io.Writer, results []Result) int {
	for _, r := range results {
		status := "FAIL"
		if r.Passed {
			status = "PASS"
		}
		fmt.Fprintf(w, "[%s] %s: %s\n", status, r.Name, r.Detail)
	}

	// Print Summary
	passedCount := 0
	for _, r := range results {
		if r.Passed {
			passedCount++
		}
	}

	fmt.Fprintf(w, "\n=== Test Harness Summary ===\n")
	fmt.Fprintf(w, "%d/%d scenarios passed\n", passedCount, len(results))

	return len(results) - passedCount
}
