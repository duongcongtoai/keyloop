-- +goose Up
DROP TABLE IF EXISTS appointments CASCADE;

CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE dealerships (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    timezone TEXT NOT NULL
);

CREATE TABLE dealership_operating_hours (
    id UUID PRIMARY KEY,
    dealership_id UUID NOT NULL REFERENCES dealerships(id) ON DELETE CASCADE,
    weekday SMALLINT NOT NULL CHECK (weekday BETWEEN 1 AND 7),
    start_time TIME NOT NULL,
    end_time TIME NOT NULL,
    CHECK (start_time < end_time)
);

CREATE TABLE resources (
    id UUID PRIMARY KEY,
    dealership_id UUID NOT NULL REFERENCES dealerships(id) ON DELETE CASCADE,
    resource_type TEXT NOT NULL CHECK (resource_type IN ('TECHNICIAN', 'SERVICE_BAY')),
    status TEXT NOT NULL DEFAULT 'ACTIVE'
);

CREATE TABLE technicians (
    resource_id UUID PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    name TEXT NOT NULL
);

CREATE TABLE service_types (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    duration_minutes INTEGER NOT NULL CHECK (duration_minutes > 0)
);

CREATE TABLE technician_qualifications (
    technician_id UUID NOT NULL REFERENCES technicians(resource_id) ON DELETE CASCADE,
    service_type_id UUID NOT NULL REFERENCES service_types(id) ON DELETE CASCADE,
    valid_until DATE,
    PRIMARY KEY (technician_id, service_type_id)
);

CREATE TABLE technician_work_schedule (
    id UUID PRIMARY KEY,
    technician_id UUID NOT NULL REFERENCES technicians(resource_id) ON DELETE CASCADE,
    weekday SMALLINT NOT NULL CHECK (weekday BETWEEN 1 AND 7),
    start_time TIME NOT NULL,
    end_time TIME NOT NULL,
    CHECK (start_time < end_time)
);

CREATE TABLE service_bays (
    resource_id UUID PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    bay_type TEXT NOT NULL
);

CREATE TABLE service_bay_service_types (
    service_bay_id UUID NOT NULL REFERENCES service_bays(resource_id) ON DELETE CASCADE,
    service_type_id UUID NOT NULL REFERENCES service_types(id) ON DELETE CASCADE,
    PRIMARY KEY (service_bay_id, service_type_id)
);

CREATE TABLE service_bay_work_schedule (
    id UUID PRIMARY KEY,
    service_bay_id UUID NOT NULL REFERENCES service_bays(resource_id) ON DELETE CASCADE,
    weekday SMALLINT NOT NULL CHECK (weekday BETWEEN 1 AND 7),
    start_time TIME NOT NULL,
    end_time TIME NOT NULL,
    CHECK (start_time < end_time)
);

CREATE TABLE resource_unavailability (
    id UUID PRIMARY KEY,
    resource_id UUID NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    start_time TIMESTAMPTZ NOT NULL,
    end_time TIMESTAMPTZ NOT NULL,
    reason TEXT,
    CHECK (start_time < end_time)
);

CREATE TABLE customers (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    email TEXT
);

CREATE TABLE vehicles (
    id UUID PRIMARY KEY,
    customer_id UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    registration_number TEXT NOT NULL,
    make TEXT,
    model TEXT
);

CREATE TABLE appointments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id UUID NOT NULL REFERENCES customers(id),
    vehicle_id UUID NOT NULL REFERENCES vehicles(id),
    dealership_id UUID NOT NULL REFERENCES dealerships(id),
    service_type_id UUID NOT NULL REFERENCES service_types(id),
    start_time TIMESTAMPTZ NOT NULL,
    end_time TIMESTAMPTZ NOT NULL,
    duration_minutes INTEGER NOT NULL,
    status TEXT NOT NULL DEFAULT 'CONFIRMED',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (start_time < end_time)
);

CREATE TABLE resource_allocations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    appointment_id UUID NOT NULL REFERENCES appointments(id) ON DELETE CASCADE,
    resource_id UUID NOT NULL REFERENCES resources(id),
    time_range TSTZRANGE NOT NULL,
    status TEXT NOT NULL DEFAULT 'ACTIVE',
    CHECK (NOT isempty(time_range)),
    CHECK (NOT lower_inf(time_range)),
    CHECK (NOT upper_inf(time_range)),
    CHECK (lower_inc(time_range)),
    CHECK (NOT upper_inc(time_range)),
    UNIQUE (appointment_id, resource_id)
);

ALTER TABLE resource_allocations
ADD CONSTRAINT no_overlapping_resource_allocations
EXCLUDE USING GIST (
    resource_id WITH =,
    time_range WITH &&
)
WHERE (status = 'ACTIVE');

-- Indexes
CREATE INDEX idx_appointments_dealership_time ON appointments (dealership_id, start_time, end_time);
CREATE INDEX idx_appointments_customer ON appointments (customer_id);
CREATE INDEX idx_appointments_vehicle ON appointments (vehicle_id);
CREATE INDEX idx_resource_allocations_resource ON resource_allocations (resource_id);
CREATE INDEX idx_resource_allocations_appointment ON resource_allocations (appointment_id);
CREATE INDEX idx_resources_dealership ON resources (dealership_id);
CREATE INDEX idx_resource_unavailability_resource ON resource_unavailability (resource_id, start_time, end_time);

-- +goose Down

DROP TABLE IF EXISTS resource_allocations CASCADE;
DROP TABLE IF EXISTS appointments CASCADE;
DROP TABLE IF EXISTS vehicles CASCADE;
DROP TABLE IF EXISTS customers CASCADE;
DROP TABLE IF EXISTS resource_unavailability CASCADE;
DROP TABLE IF EXISTS service_bay_work_schedule CASCADE;
DROP TABLE IF EXISTS service_bay_service_types CASCADE;
DROP TABLE IF EXISTS service_bays CASCADE;
DROP TABLE IF EXISTS technician_work_schedule CASCADE;
DROP TABLE IF EXISTS technician_qualifications CASCADE;
DROP TABLE IF EXISTS service_types CASCADE;
DROP TABLE IF EXISTS technicians CASCADE;
DROP TABLE IF EXISTS resources CASCADE;
DROP TABLE IF EXISTS dealership_operating_hours CASCADE;
DROP TABLE IF EXISTS dealerships CASCADE;

-- Recreate old placeholder appointments table from 00001
CREATE TABLE appointments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id UUID NOT NULL,
    vehicle_id UUID NOT NULL,
    dealership_id UUID NOT NULL,
    service_type TEXT NOT NULL,
    technician_id UUID,
    service_bay_id UUID,
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT appointments_time_valid CHECK (ends_at > starts_at)
);

CREATE INDEX appointments_dealership_time_idx
    ON appointments (dealership_id, starts_at, ends_at);
CREATE INDEX appointments_technician_time_idx
    ON appointments (technician_id, starts_at, ends_at);
CREATE INDEX appointments_bay_time_idx
    ON appointments (service_bay_id, starts_at, ends_at);
