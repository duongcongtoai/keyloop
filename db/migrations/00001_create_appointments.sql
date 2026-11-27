-- +goose Up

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

-- +goose Down

DROP TABLE appointments;
