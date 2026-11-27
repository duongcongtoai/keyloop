package queue

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGenerateGooseStructureMigrations verifies the generated table and index migrations.
func TestGenerateGooseStructureMigrations(t *testing.T) {
	tableName := "queue_items"
	migrations := GenerateGooseStructureMigrations(tableName)
	require.Len(t, migrations, 2)

	// Item 1

	// Check filename suffix of first migration
	assert.Equal(t, "create_queue_items_structure.sql", migrations[0].FileNameSuffix)
	// Check that SQL of first migration contains expected elements
	sql := migrations[0].Sql
	assert.Contains(t, sql, "-- +goose Up")
	assert.Contains(t, sql, fmt.Sprintf("CREATE TABLE %s", tableName))
	assert.Contains(t, sql, "id UUID PRIMARY KEY")
	assert.Contains(t, sql, "record_id UUID NOT NULL")
	assert.Contains(t, sql, "queue_status TEXT NOT NULL DEFAULT 'queued'")
	assert.Contains(t, sql, "do_not_execute_before TIMESTAMPTZ NULL")
	assert.Contains(t, sql, "attempts INT NOT NULL DEFAULT 0")
	assert.Contains(t, sql, "created_at TIMESTAMPTZ")
	assert.Contains(t, sql, "last_modified_at TIMESTAMPTZ")
	assert.Contains(t, sql, "started_at TIMESTAMPTZ NULL")
	assert.Contains(t, sql, "expires_at TIMESTAMPTZ NULL")

	// Check indexes
	assert.Contains(t, sql, fmt.Sprintf("CREATE INDEX idx_%s_queue_status ON %s(queue_status)", tableName, tableName))
	assert.Contains(t, sql, fmt.Sprintf("CREATE INDEX idx_%s_record_id ON %s(record_id)", tableName, tableName))
	assert.Contains(t, sql, fmt.Sprintf("CREATE INDEX idx_%s_do_not_execute_before ON %s(do_not_execute_before)", tableName, tableName))
	assert.Contains(t, sql, fmt.Sprintf("CREATE INDEX idx_%s_expires_at ON %s(expires_at)", tableName, tableName))
	assert.Contains(t, sql, fmt.Sprintf("CREATE INDEX idx_%s_status_due_created ON %s(queue_status, do_not_execute_before, created_at)", tableName, tableName))

	// Check that table name is used correctly throughout
	tableNameCount := strings.Count(sql, tableName)
	assert.GreaterOrEqual(t, tableNameCount, 8) // Should appear multiple times

	// Item 2

	// Check filename suffix of first migration
	assert.Equal(t, "add_priority_queue_items_structure.sql", migrations[1].FileNameSuffix)
	// Check that SQL of first migration contains expected elements
	sql = migrations[1].Sql
	assert.Contains(t, sql, "-- +goose Up")
	assert.Contains(t, sql, fmt.Sprintf("ALTER TABLE %s", tableName))
	assert.Contains(t, sql, "priority SMALLINT NOT NULL DEFAULT 0")

	// Check indexes
	assert.Contains(t, sql, fmt.Sprintf("CREATE INDEX idx_%s_priority ON %s(priority)", tableName, tableName))
}

// TestGenerateGoosePermissionMigrations verifies the generated permission migrations.
func TestGenerateGoosePermissionMigrations(t *testing.T) {
	tests := []struct {
		name                   string
		projectName            string
		tableName              string
		expectedRole           string
		expectedFileNameSuffix string
	}{
		{
			name:                   "project with dashes",
			projectName:            "my-service",
			tableName:              "queue_items",
			expectedRole:           "my_service",
			expectedFileNameSuffix: "create_queue_items_permissions.sql",
		},
		{
			name:                   "project with underscores",
			projectName:            "my_service",
			tableName:              "upload_queues",
			expectedRole:           "my_service",
			expectedFileNameSuffix: "create_upload_queues_permissions.sql",
		},
		{
			name:                   "simple project name",
			projectName:            "api",
			tableName:              "tasks",
			expectedRole:           "api",
			expectedFileNameSuffix: "create_tasks_permissions.sql",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := GenerateGoosePermissionMigrations(tt.projectName, tt.tableName)
			require.Len(t, files, 1)

			// Check filename suffix
			assert.Equal(t, tt.expectedFileNameSuffix, files[0].FileNameSuffix)

			// Check goose directives
			sql := files[0].Sql
			assert.Contains(t, sql, "-- +goose Up")

			// Check grants
			assert.Contains(t, sql, fmt.Sprintf("GRANT ALL PRIVILEGES ON TABLE %s TO %s_writer", tt.tableName, tt.expectedRole))
			assert.Contains(t, sql, fmt.Sprintf("GRANT SELECT ON TABLE %s TO %s_reader", tt.tableName, tt.expectedRole))

			// Verify dashes are replaced with underscores in role names
			assert.NotContains(t, sql, "-_writer")
			assert.NotContains(t, sql, "-_reader")
		})
	}
}
