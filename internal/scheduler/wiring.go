package scheduler

import (
	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/internal/scheduler/service"
)

// _ asserts that the GORM repository satisfies the service port; the wiring in
// cmd/server depends on it. The assertion lives here, at the composition root,
// because model must not import service.
var _ service.Store = (*model.GormStore)(nil)
