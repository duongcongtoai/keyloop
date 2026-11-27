package scheduler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

// Handler handles HTTP requests for the Unified Service Scheduler.
type Handler struct {
	svc    *Service
	logger zerolog.Logger
}

// NewHandler creates a new Handler instance.
func NewHandler(svc *Service, logger zerolog.Logger) *Handler {
	return &Handler{
		svc:    svc,
		logger: logger,
	}
}

// RegisterRoutes registers all scheduler routes on the provided ServeMux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /appointments", h.CreateAppointment)
	mux.HandleFunc("GET /appointments/{id}", h.GetAppointment)
	mux.HandleFunc("GET /appointments", h.ListAppointments)
	mux.HandleFunc("PATCH /appointments/{id}/cancel", h.CancelAppointment)
	mux.HandleFunc("POST /appointments/{id}/cancel", h.CancelAppointment)
	mux.HandleFunc("GET /availability", h.CheckAvailability)
	mux.HandleFunc("GET /dealerships", h.ListDealerships)
	mux.HandleFunc("GET /service-types", h.ListServiceTypes)
	mux.HandleFunc("GET /health", h.HealthCheck)
}

// CreateAppointment handles POST /appointments requests.
func (h *Handler) CreateAppointment(w http.ResponseWriter, r *http.Request) {
	var req CreateAppointmentRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		h.logger.Debug().Err(err).Msg("failed to decode create appointment request")
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	resp, err := h.svc.CreateAppointment(r.Context(), req)
	if err != nil {
		h.handleError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, resp)
}

// GetAppointment handles GET /appointments/{id} requests.
func (h *Handler) GetAppointment(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid appointment uuid format")
		return
	}

	resp, err := h.svc.GetAppointment(r.Context(), id)
	if err != nil {
		h.handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

// ListAppointments handles GET /appointments requests.
func (h *Handler) ListAppointments(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var filter AppointmentFilter

	if custIDStr := query.Get("customerId"); custIDStr != "" {
		custID, err := uuid.Parse(custIDStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid customerId parameter")
			return
		}
		filter.CustomerID = &custID
	}

	if dealIDStr := query.Get("dealershipId"); dealIDStr != "" {
		dealID, err := uuid.Parse(dealIDStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid dealershipId parameter")
			return
		}
		filter.DealershipID = &dealID
	}

	if statusStr := query.Get("status"); statusStr != "" {
		filter.Status = &statusStr
	}

	appointments, err := h.svc.ListAppointments(r.Context(), filter)
	if err != nil {
		h.handleError(w, err)
		return
	}

	if appointments == nil {
		appointments = []Appointment{}
	}

	writeJSON(w, http.StatusOK, appointments)
}

// CancelAppointment handles cancellation PATCH/POST requests for appointments.
func (h *Handler) CancelAppointment(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid appointment uuid format")
		return
	}

	err = h.svc.CancelAppointment(r.Context(), id)
	if err != nil {
		h.handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// CheckAvailability handles GET /availability requests.
func (h *Handler) CheckAvailability(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	dealIDStr := query.Get("dealershipId")
	if dealIDStr == "" {
		writeError(w, http.StatusBadRequest, "missing dealershipId parameter")
		return
	}
	dealershipID, err := uuid.Parse(dealIDStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid dealershipId parameter")
		return
	}

	serviceTypeIDStr := query.Get("serviceTypeId")
	if serviceTypeIDStr == "" {
		writeError(w, http.StatusBadRequest, "missing serviceTypeId parameter")
		return
	}
	serviceTypeID, err := uuid.Parse(serviceTypeIDStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid serviceTypeId parameter")
		return
	}

	startTimeStr := query.Get("startTime")
	if startTimeStr == "" {
		writeError(w, http.StatusBadRequest, "missing startTime parameter")
		return
	}
	startTime, err := time.Parse(time.RFC3339, startTimeStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid startTime parameter format (expected RFC3339)")
		return
	}

	req := CheckAvailabilityRequest{
		DealershipID:  dealershipID,
		ServiceTypeID: serviceTypeID,
		StartTime:     startTime,
	}

	resp, err := h.svc.CheckAvailability(r.Context(), req)
	if err != nil {
		h.handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

// ListDealerships handles GET /dealerships requests.
func (h *Handler) ListDealerships(w http.ResponseWriter, r *http.Request) {
	dealerships, err := h.svc.ListDealerships(r.Context())
	if err != nil {
		h.handleError(w, err)
		return
	}

	if dealerships == nil {
		dealerships = []Dealership{}
	}

	writeJSON(w, http.StatusOK, dealerships)
}

// ListServiceTypes handles GET /service-types requests.
func (h *Handler) ListServiceTypes(w http.ResponseWriter, r *http.Request) {
	serviceTypes, err := h.svc.ListServiceTypes(r.Context())
	if err != nil {
		h.handleError(w, err)
		return
	}

	if serviceTypes == nil {
		serviceTypes = []ServiceType{}
	}

	writeJSON(w, http.StatusOK, serviceTypes)
}

// HealthCheck handles GET /health requests.
func (h *Handler) HealthCheck(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleError translates domain errors into appropriate HTTP responses.
func (h *Handler) handleError(w http.ResponseWriter, err error) {
	h.logger.Error().Err(err).Msg("request error encountered")

	switch {
	case errors.Is(err, ErrInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrVehicleCustomerMismatch):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, ErrOutsideOperatingHours):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, ErrConflict) || errors.Is(err, ErrNoEligibleTechnician) || errors.Is(err, ErrNoEligibleBay):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

// writeJSON writes JSON response.
func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		// Log or handle JSON encode error if needed
	}
}

// writeError writes an error message as JSON to the HTTP response writer.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
