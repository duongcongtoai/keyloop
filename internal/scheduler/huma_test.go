package scheduler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
)

// TestMapError is the unit form of the error contract the HTTP-level tests used
// to cover: every domain error keeps its established status code and is served as
// the legacy {"error": "..."} application/json body, the business-rule rejections
// deliberately stay 422, and an unrecognised error collapses to a 500 whose
// message never leaks the cause. A wrapped sentinel maps like the sentinel
// itself, which is what proves the matching runs on errors.Is rather than on
// error text.
func TestMapError(t *testing.T) {
	tests := []struct {
		// name describes the domain error under test.
		name string
		// err is the error a handler returns to Huma.
		err error
		// wantStatus is the HTTP status the client must see.
		wantStatus int
		// wantMsg is the message of the legacy error body.
		wantMsg string
	}{
		{
			name: "invalid input is a 400", err: model.ErrInvalidInput,
			wantStatus: http.StatusBadRequest, wantMsg: model.ErrInvalidInput.Error(),
		},
		{
			name: "not found is a 404", err: model.ErrNotFound,
			wantStatus: http.StatusNotFound, wantMsg: model.ErrNotFound.Error(),
		},
		{
			name: "conflict is a 409", err: model.ErrConflict,
			wantStatus: http.StatusConflict, wantMsg: model.ErrConflict.Error(),
		},
		{
			name: "no eligible technician is a 409", err: model.ErrNoEligibleTechnician,
			wantStatus: http.StatusConflict, wantMsg: model.ErrNoEligibleTechnician.Error(),
		},
		{
			name: "no eligible bay is a 409", err: model.ErrNoEligibleBay,
			wantStatus: http.StatusConflict, wantMsg: model.ErrNoEligibleBay.Error(),
		},
		{
			name: "vehicle mismatch keeps the business-rule 422", err: model.ErrVehicleCustomerMismatch,
			wantStatus: http.StatusUnprocessableEntity, wantMsg: model.ErrVehicleCustomerMismatch.Error(),
		},
		{
			name: "outside operating hours keeps the business-rule 422", err: model.ErrOutsideOperatingHours,
			wantStatus: http.StatusUnprocessableEntity, wantMsg: model.ErrOutsideOperatingHours.Error(),
		},
		{
			name: "a wrapped conflict is still a 409", err: fmt.Errorf("reserve slot: %w", model.ErrConflict),
			wantStatus: http.StatusConflict, wantMsg: "reserve slot: scheduling conflict",
		},
		{
			name: "an unknown error is a 500 with a fixed message", err: errors.New("boom"),
			wantStatus: http.StatusInternalServerError, wantMsg: "internal server error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mapError(tc.err)

			statusErr, ok := got.(huma.StatusError)
			require.True(t, ok, "mapError must return a huma.StatusError, got %T", got)
			assert.Equal(t, tc.wantStatus, statusErr.GetStatus())

			filter, ok := got.(huma.ContentTypeFilter)
			require.True(t, ok, "mapError must return an error that fixes the content type, got %T", got)
			assert.Equal(t, "application/json", filter.ContentType("application/json"),
				"domain errors must not be served as problem+json")

			assert.Equal(t, tc.wantMsg, got.Error())
		})
	}
}

// TestValidationErrorsAreRewrittenTo400 covers the process-global huma.NewError
// override installErrorHandling installs: Huma's own 422 validation failures
// become a 400 that keeps the RFC 9457 model and its errors[] detail, while every
// other status is served as the legacy {"error": "..."} application/json body.
//
// Nothing is restored afterwards on purpose. The override is global and meant to
// stay for the life of the process, and installErrorHandling guards it with a
// sync.Once, so it is safe to call from any number of tests in any order. Calling
// it twice here also proves that guard: a second, wrapping install would turn the
// already-rewritten 400 into the legacy body instead of an ErrorModel.
func TestValidationErrorsAreRewrittenTo400(t *testing.T) {
	installErrorHandling()
	installErrorHandling()

	rewritten := huma.NewError(http.StatusUnprocessableEntity, "validation failed", errors.New("bad field"))
	assert.Equal(t, http.StatusBadRequest, rewritten.GetStatus())

	problem, ok := rewritten.(*huma.ErrorModel)
	require.True(t, ok, "a validation failure must stay a huma.ErrorModel, got %T", rewritten)
	assert.Equal(t, http.StatusBadRequest, problem.Status)
	assert.Equal(t, "Bad Request", problem.Title)
	assert.Equal(t, "validation failed", problem.Detail, "the detail must survive the rewrite")
	require.Len(t, problem.Errors, 1)
	assert.Equal(t, "bad field", problem.Errors[0].Message)
	assert.Equal(t, "application/problem+json", problem.ContentType("application/json"))

	// Any other status takes the legacy branch, including a body-decode failure
	// Huma already reports as 400.
	legacy := huma.NewError(http.StatusBadRequest, "nope")
	assert.Equal(t, http.StatusBadRequest, legacy.GetStatus())
	assert.Equal(t, "nope", legacy.Error())
	_, isProblem := legacy.(*huma.ErrorModel)
	assert.False(t, isProblem, "only validation failures use the problem+json model")

	filter, ok := legacy.(huma.ContentTypeFilter)
	require.True(t, ok, "the legacy body must fix its own content type, got %T", legacy)
	assert.Equal(t, "application/json", filter.ContentType("application/json"))
}

// TestFailLogsDomainErrors covers the logging half of fail, the part TestMapError
// does not own: Huma writes whatever a handler returns and never logs it, so fail
// must record every error once at error level with the message "request failed"
// while still returning the mapped StatusError. The status mapping itself is
// pinned by TestMapError and is not re-tested here.
func TestFailLogsDomainErrors(t *testing.T) {
	t.Run("logs the domain error and maps it", func(t *testing.T) {
		var logs bytes.Buffer
		err := fmt.Errorf("book: %w", model.ErrConflict)

		got := fail(context.Background(), zerolog.New(&logs), "create-appointment", err)

		statusErr, ok := got.(huma.StatusError)
		require.True(t, ok, "fail must return a huma.StatusError, got %T", got)
		assert.Equal(t, http.StatusConflict, statusErr.GetStatus())

		filter, ok := got.(huma.ContentTypeFilter)
		require.True(t, ok, "fail must return an error that fixes the content type, got %T", got)
		assert.Equal(t, "application/json", filter.ContentType("application/json"))

		assert.Contains(t, logs.String(), `"message":"request failed"`)
		assert.Contains(t, logs.String(), err.Error(), "the wrapped text must be logged so operators see the full context")
	})

	t.Run("unknown error is logged but never leaks", func(t *testing.T) {
		var logs bytes.Buffer
		cause := errors.New("dial tcp 10.0.0.1:5432: connection refused")

		got := fail(context.Background(), zerolog.New(&logs), "create-appointment", cause)

		statusErr, ok := got.(huma.StatusError)
		require.True(t, ok, "fail must return a huma.StatusError, got %T", got)
		assert.Equal(t, http.StatusInternalServerError, statusErr.GetStatus())
		assert.Equal(t, "internal server error", got.Error())
		assert.NotContains(t, got.Error(), "5432", "the cause must not reach the client message")

		assert.Contains(t, logs.String(), `"message":"request failed"`)
		assert.Contains(t, logs.String(), cause.Error(), "the operator still sees the real cause")
	})
}
