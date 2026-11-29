# Unified Service Scheduler

## System Design Document

**Project:** Keyloop Coding Challenge

**Domain:** Ownership

**Version:** 1.0

**Architecture:** Modular Monolith

**Proposed Stack:** Go, PostgreSQL, REST API

---

# 1. Executive Summary

The Unified Service Scheduler is an appointment booking system designed to replace manual dealership service booking processes.

The system allows customers to request service appointments for their vehicles at a specific dealership and time.

Before confirming an appointment, the system must ensure that:

1. The dealership is operating during the requested period.
2. At least one compatible ServiceBay is available for the entire service duration.
3. At least one qualified Technician is available for the entire service duration.
4. Neither resource is already allocated to another appointment during the requested interval.

Once these conditions are satisfied, the system creates a persistent Appointment record and atomically allocates both resources.

The primary architectural challenge is maintaining scheduling consistency when multiple booking requests are processed concurrently.

The proposed solution uses PostgreSQL transactions and database-enforced exclusion constraints to guarantee that a ServiceBay or Technician cannot be allocated to overlapping appointments.

## 1.1 Design Principles

- **Consistency first:** Never confirm an appointment without successfully allocating all required resources.
- **Separation of concerns:** Separate resource eligibility, availability calculation, and resource allocation.
- **Database-enforced integrity:** Critical scheduling invariants must not depend solely on application-level validation.
- **Extensibility:** Support different dealership operating hours, technician shifts, bay schedules, and resource-specific exceptions.
- **Simplicity:** Start with a modular monolith rather than introducing unnecessary distributed infrastructure.

---

# 2. Requirements and Scope

## 2.1 Functional Requirements

| ID | Requirement | Description |
| --- | --- | --- |
| FR-01 | Appointment Request | A customer can request an appointment for a vehicle, service type, dealership, and desired start time. |
| FR-02 | Service Duration | The system determines the appointment duration from service configuration. |
| FR-03 | Technician Eligibility | Only technicians qualified to perform the requested service can be assigned. |
| FR-04 | Bay Compatibility | Only ServiceBays compatible with the requested service can be assigned. |
| FR-05 | Availability Check | Both resources must be available for the entire requested interval. |
| FR-06 | Appointment Creation | Create a persistent appointment upon successful resource allocation. |
| FR-07 | Resource Allocation | Associate the appointment with exactly one Technician and one ServiceBay. |
| FR-08 | Double Booking Prevention | Prevent overlapping allocations of the same resource. |

## 2.2 Non-functional Requirements

| Requirement | Approach |
| --- | --- |
| Consistency | Database transactions and exclusion constraints |
| Reliability | Atomic booking operations; conflicting allocations rejected and retried with another candidate pair |
| Scalability | Stateless application instances and PostgreSQL |
| Performance | Indexed scheduling queries and bounded availability searches |
| Maintainability | Modular architecture and clear domain boundaries |
| Observability | Structured logging, Prometheus metrics, and distributed tracing |
| Extensibility | Independent resource schedules and configurable service requirements |

## 2.3 Scope

### Included

- Dealership management.
- ServiceBay management.
- Technician management.
- Technician qualifications.
- Recurring schedules.
- Availability exceptions.
- Appointment booking.
- Resource allocation.
- Concurrent booking protection.

### Out of scope for the initial implementation

- Payments.
- Customer authentication and authorization.
- Appointment notifications.
- Multiple technicians per appointment.
- Multiple services in one appointment.
- Cross-dealership resource sharing.
- Advanced scheduling optimization.
- Automated rescheduling.

---

# 3. Domain Model and Terminology

## 3.1 Core Entities

| Entity | Description |
| --- | --- |
| Customer | Person requesting the service. |
| Vehicle | Vehicle associated with a customer. |
| Dealership | Physical location providing vehicle services. |
| ServiceType | Type of maintenance or repair service. |
| Technician | Employee qualified to perform specific services. |
| ServiceBay | Physical workspace where a vehicle is serviced. |
| Appointment | Confirmed booking containing customer, vehicle, service, and time information. |
| Resource | Common representation of a schedulable entity, such as a Technician or ServiceBay. |
| ResourceAllocation | Reservation of a resource for a particular appointment and time interval. |

## 3.2 Important Scheduling Concepts

**Resource eligibility**

Determines whether a resource is suitable for a requested service.

Examples:

- Technician possesses the required qualification.
- ServiceBay supports the requested service.
- Resource belongs to the requested dealership.

**Resource availability**

Determines whether an eligible resource is free for the requested time interval.

**Recurring schedule**

Defines the normal working or operating hours of a resource.

**Availability exception**

Represents a temporary period during which a resource cannot be used.

Examples:

- Technician annual leave.
- Technician training.
- Equipment maintenance.
- Internal ServiceBay reservations.

**Resource allocation**

Represents an exclusive reservation of a resource for an appointment.

**Atomic booking**

The operation of creating an appointment and allocating all required resources as one indivisible database transaction.

---

# 4. High-level Architecture

## 4.1 Architecture Diagram

```
                   +----------------------+
                   |       Client         |
                   |                      |
                   | Web App / API Client |
                   +----------------------+
                               |
                               | HTTPS
                               v
             +------------------------------------+
             |            HTTP Handler            |
             |     internal/scheduler/huma.go     |
             |                                    |
             |     Huma v2 Route Registration     |
             |          Request Decoding          |
             |      Error To Status Mapping       |
             +------------------------------------+
                               |
                               v
             +------------------------------------+
             |          Booking Service           |
             |          service.Booking           |
             |                                    |
             |        Business Validation         |
             |   Service Duration And End Time    |
             |  Schedule Window, Operating Hours  |
             |   Candidate Pair Walk And Retry    |
             |                                    |
             |      Declares The Store Port       |
             +------------------------------------+
                               |
                               | Store Port
                               v
             +------------------------------------+
             |               Store                |
             |          model.GormStore           |
             |                                    |
             |      Eligibility SQL Queries       |
             | Transactional Appointment Creation |
             |     Transactional Cancellation     |
             +------------------------------------+
                               |
                               v
             +------------------------------------+
             |             PostgreSQL             |
             |                                    |
             |         Business Entities          |
             |             Schedules              |
             |      Availability Exceptions       |
             |            Appointments            |
             |        Resource Allocations        |
             |                                    |
             |       Exclusion Constraints        |
             |                                    |
             |             btree_gist             |
             |       Half-Open [start, end)       |
             +------------------------------------+

        Cross-cutting concerns:
        Structured Logging | Prometheus Metrics | Distributed Tracing
```

## 4.2 Component Responsibilities

Earlier drafts of this document named three components that do not exist as separate types: a booking orchestrator, an availability engine, and a booking manager. In the implementation those roles are SQL queries plus one transaction behind a single port, and one method on `service.Booking`. The subsections below name the layers that exist in the code.

### HTTP Handler

`internal/scheduler/huma.go` is the composition root for the API.

Responsible for:

- Registering routes with Huma v2.
- Decoding requests and validating the wire format.
- Mapping domain sentinel errors to HTTP statuses in `mapError`.
- Serving the generated OpenAPI document.

### Booking Service

`service.Booking` in `internal/scheduler/service` holds the workflow.

Responsible for:

- Validating the business relationships between customer, vehicle, dealership, and service type.
- Deriving the end time from the service duration.
- Building the schedule window and rejecting bookings outside operating hours.
- Reading candidate resources and walking the candidate pairs.
- Mapping failures to domain errors.

The same layer declares the `Store` port it depends on.

### Store

`model.GormStore` in `internal/scheduler/model` implements the `Store` port.

Responsible for:

- Eligibility and availability reads, expressed as SQL queries.
- Appointment creation and cancellation, each inside a transaction.

Availability is a snapshot read. It does not guarantee that a resource is still free when the write happens. The database remains the final authority on resource allocation.

### PostgreSQL

Persists every domain table and enforces the scheduling invariants through `btree_gist` exclusion constraints on `resource_allocations`.

---

# 5. Domain Model and Database Schema

## 5.1 Entity Relationship Diagram

```
                         DEALERSHIP
                              |
             +----------------+----------------+
             |                |                |
             v                v                v
        OPERATING HOURS   TECHNICIAN       SERVICE BAY
                              |                |
                              |                |
                              v                v
                       TECH SCHEDULE      BAY SCHEDULE
                              |                |
                              +-------+--------+
                                      |
                                      v
                                  RESOURCES
                                      |
                                      |
                              AVAILABILITY
                               EXCEPTIONS

 CUSTOMER                SERVICE TYPE
    |                         |
    v                         |
  VEHICLE                     |
    |                         |
    +------------+------------+
                 |
                 v
             APPOINTMENT
                 |
                 v
         RESOURCE ALLOCATION
                 |
                 v
             RESOURCES
```

## 5.2 Tables

The complete DDL lives in the Goose migration files under `migrations/`, where every new table is introduced by a numbered migration file. This section is a summary of the tables, not a schema specification.

| Table | Purpose |
| --- | --- |
| `dealerships` | Physical service location; carries its IANA timezone, such as `Europe/Berlin`. |
| `dealership_operating_hours` | When the dealership operates, as recurring weekday intervals; multiple intervals per weekday are supported. |
| `resources` | Common identity for anything schedulable, `TECHNICIAN` or `SERVICE_BAY`, so scheduling and allocation work on one identity. |
| `technicians` | Technician detail on top of its resource row. |
| `technician_qualifications` | Which service types a technician may perform, with optional expiry; eligibility, not availability. |
| `technician_work_schedule` | Recurring weekday working hours of a technician; multiple shifts per day are supported. |
| `service_bays` | Physical workspace detail on top of its resource row. |
| `service_bay_service_types` | Which service types a bay supports. |
| `service_bay_work_schedule` | Recurring weekday operating hours of a bay, independent of dealership operating hours. |
| `resource_unavailability` | Temporary blocked intervals for a resource, such as leave, training, or maintenance. |
| `service_types` | The service catalogue; fixed duration in minutes per service type. |
| `customers` | Person requesting service. |
| `vehicles` | Customer's vehicle. |
| `appointments` | The confirmed booking: customer, vehicle, dealership, service type, interval, and a snapshot of the agreed duration. |
| `resource_allocations` | Exclusive reservation of one resource for one appointment over a `TSTZRANGE`; protected by the exclusion constraint in section 6. |

## 5.3 Schema Notes

- Every appointment produces exactly two `resource_allocations` rows, one for the technician and one for the service bay.
- Allocation and exception intervals are half-open `[start, end)`, matching PostgreSQL `TSTZRANGE`. See section 6.
- Recurring schedules are weekday and time-of-day values interpreted in the dealership's timezone. Appointment timestamps are stored in UTC.
- `appointments` stores a duration snapshot, so later service-configuration changes never silently alter a confirmed booking.
- Overlapping unavailability rows are allowed and are merged during availability calculation.
- Uniqueness and range-overlap rules are enforced in the database, not in application code. The only extension that must exist is:

  ```
  CREATE EXTENSION IF NOT EXISTS btree_gist;
  ```

  Section 6 describes the exclusion constraint that uses it.

---

# 6. Scheduling and Availability Logic

## 6.1 Availability Model

The system uses three levels of scheduling information.

**Dealership operating hours**

Define the overall service operating window.

**Resource working schedules**

Define when an individual Technician or ServiceBay is scheduled to operate.

**Resource availability exceptions**

Define temporary unavailable periods.

The effective availability is calculated by intersecting schedules and subtracting unavailable periods.

For a Technician:

```
Technician Availability =
    Dealership Operating Hours
    INTERSECT
    Technician Working Schedule
    MINUS
    Technician Exceptions
    MINUS
    Existing Allocations
```

For a ServiceBay:

```
ServiceBay Availability =
    Dealership Operating Hours
    INTERSECT
    ServiceBay Working Schedule
    MINUS
    ServiceBay Exceptions
    MINUS
    Existing Allocations
```

Both resources must cover the entire requested interval.

## 6.2 Time Interval Representation

Use half-open intervals:

```
[start_time, end_time)
```

The start is inclusive and the end is exclusive.

Example:

```
Appointment A: 09:00 - 10:00
Appointment B: 10:00 - 11:00

No conflict.
```

However:

```
Appointment A: 09:00 - 10:00
Appointment B: 09:30 - 10:30

Conflict.
```

PostgreSQL `TSTZRANGE` supports this representation natively.

## 6.3 Booking Workflow

```
Customer
   |
   | POST /appointments
   |
   v
+--------------------------------+
| HTTP Handler + Booking Service |
|                                |
|    - Wire format validated     |
|       - Customer exists        |
| - Vehicle belongs to customer  |
|      - Dealership exists       |
|        - Service exists        |
+--------------------------------+
   |
   v
+--------------------------------+
|        Booking Service         |
|                                |
|     End = Start + Duration     |
|   Schedule Window Derived In   |
|    The Dealership Timezone     |
+--------------------------------+
   |
   v
+--------------------------------+
|   Store: eligibility queries   |
|                                |
| One predicate-based SQL query  |
|      per branch: schedule      |
|    containment, exceptions,    |
|      existing allocations      |
+--------------------------------+
   |
   |
   v
   +------------------------+
   |                        |
   v                        v
FindEligibleTechnicians    FindEligibleServiceBays
   |                        |
   v                        v
Qualification Valid        Supports Service Type
   |                        |
   v                        v
Schedule Contains Window   Schedule Contains Window
   |                        |
   v                        v
No Exception Overlap       No Exception Overlap
   |                        |
   v                        v
No Active Allocation       No Active Allocation
   |-----------+------------|
               |
               v
        Available resource pair?
            +--------+--------+
            |                 |
           No                Yes
            |                 |
            v                 v
         HTTP 409  Booking Service <-------------------+
                   Select next candidate pair          |
                              |                        |
                              v                        |
                   Store: CreateAppointment            |
                   One transaction inserts the         |
                   appointment plus the two            |
                   allocation rows                     |
                              |                        |
                              v                        |
                         Commit OK?                    |
                              |                        |
                         +-----+-----+                 |
                         |         |                   |
                        Yes       No                   |
                         |         |                   |
                         v         v                   |
                     HTTP 201    Exclusion Constraint  |
                     With Both   Violation: Rollback   |
                     Allocations           |           |
                                           v           |
                                More Candidate Pairs?  |
                                           |           |
                                      +-----+-----+    |
                                      |         |      |
                                     No        Yes     |
                                      |         +------+
                                      v
                                    HTTP 409
```

## 6.4 Booking Sequence Diagram

The diagram follows the real call path, including the bounded pairwise retry driven by the exclusion constraint.

```mermaid
sequenceDiagram
    participant H as HTTP_Handler_huma.go
    participant S as Booking_Service_service.Booking
    participant St as Store_model.GormStore
    participant DB as PostgreSQL

    H->>S: CreateAppointment(decoded request)
    S->>St: Read dealership, service type, customer, vehicle
    St-->>S: Domain records
    S->>S: Check vehicle belongs to customer
    S->>S: Derive end time and schedule window
    S->>St: ListOperatingHours
    St-->>S: Operating hours
    S->>S: IsWithinOperatingHours
    S->>St: FindEligibleTechnicians
    St->>DB: Technician eligibility query
    DB-->>St: Technician ids
    St-->>S: Candidate technicians
    S->>St: FindEligibleServiceBays
    St->>DB: Bay eligibility query
    DB-->>St: Bay ids
    St-->>S: Candidate bays
    alt Empty candidate lists
        S-->>H: 409 conflict or 422 rule violation
    else Candidates found
        S->>S: Select next technician and bay pair
        S->>St: CreateAppointment(candidate pair)
        St->>DB: BEGIN, INSERT appointment and two allocations
        DB-->>St: Constraint result
        St-->>S: Committed or ErrConflict
    end
    alt Exclusion constraint violation
        S->>S: On conflict, retry next pair
        S-->>H: HTTP 409 after every pair conflicts
    else Allocations accepted
        S-->>H: HTTP 201 with assigned resources
    end
```

## 6.5 Resource Eligibility

Technician eligibility:

- Belongs to the requested dealership.
- Has the required qualification.
- Qualification is valid at the appointment date.
- Resource is active.

ServiceBay eligibility:

- Belongs to the requested dealership.
- Supports the requested service.
- Resource is active.

Eligibility and availability must remain separate concepts.

## 6.6 Resource Selection

The initial implementation uses a First Available strategy.

The system selects the first eligible Technician and ServiceBay that can cover the requested interval.

More advanced strategies can be introduced later:

- Least Utilized.
- Best Fit.
- Load Balancing.
- Scheduling Optimization.

## 6.7 Concurrency and Double Booking Prevention

A simple availability check followed by an insert is insufficient.

Two concurrent requests can both observe the same resource as available.

This is a Time-of-check to Time-of-use (TOCTOU) race condition.

The solution is to enforce allocation consistency in PostgreSQL.

Enable the extension:

```
CREATE EXTENSION IF NOT EXISTS btree_gist;
```

Add an exclusion constraint:

```
ALTER TABLE resource_allocations
ADD CONSTRAINT no_overlapping_resource_allocations
EXCLUDE USING GIST (
    resource_id WITH =,
    time_range WITH &&
)
WHERE (status = 'ACTIVE');
```

This guarantees that two active allocations cannot reserve the same resource during overlapping intervals.

The database becomes the final authority on resource availability.

## 6.8 Atomic Booking Transaction

Creating an appointment and allocating both resources must happen in a single transaction.

```
BEGIN TRANSACTION

    Create Appointment

    Allocate Technician

    Allocate ServiceBay

COMMIT
```

If any operation fails:

```
ROLLBACK
```

Nothing is persisted.

The application should catch exclusion constraint violations and either:

- Retry with another candidate resource.
- Return a scheduling conflict if no alternative exists.

A bounded retry strategy prevents excessive database contention.

Redis or distributed locks are not required for this initial architecture.

---

# 7. REST API Design

## 7.1 Endpoints

| Method | Endpoint | Description |
| --- | --- | --- |
| POST | `/appointments` | Create appointment |
| GET | `/appointments/{id}` | Retrieve appointment |
| GET | `/appointments` | List appointments |
| PATCH | `/appointments/{id}/cancel` | Cancel appointment |
| GET | `/availability` | Check available resources |
| GET | `/dealerships` | List dealerships |
| GET | `/service-types` | List services |

## 7.2 Create Appointment

Request:

```
{
  "customerId": "customer-123",
  "vehicleId": "vehicle-456",
  "dealershipId": "dealer-789",
  "serviceTypeId": "oil-change",
  "startTime": "2026-12-01T10:00:00+01:00"
}
```

The client does not provide the end time.

The backend determines it using service configuration.

Response:

```
{
  "id": "appointment-123",
  "status": "CONFIRMED",
  "customerId": "customer-123",
  "vehicleId": "vehicle-456",
  "dealershipId": "dealer-789",
  "serviceTypeId": "oil-change",
  "startTime": "2026-12-01T09:00:00Z",
  "endTime": "2026-12-01T10:00:00Z",
  "resources": {
    "technicianId": "tech-001",
    "serviceBayId": "bay-001"
  }
}
```

## 7.3 HTTP Status Codes

| Status | Meaning |
| --- | --- |
| 201 | Appointment successfully created |
| 400 | Invalid request |
| 404 | Requested entity not found |
| 409 | Resource scheduling conflict |
| 422 | Business rule violation |
| 500 | Unexpected internal error |

---

# 8. Appointment Lifecycle

The initial appointment lifecycle is intentionally simple.

```
             +-------------+
             |  CONFIRMED  |
             +-------------+
                    |
           +--------+--------+
           |                 |
           v                 v
      +----------+      +-----------+
      | CANCELLED|      | COMPLETED |
      +----------+      +-----------+
```

Cancellation must release both resource allocations in the same database transaction.

Historical appointment records are retained.

For the initial implementation, booking confirmation is immediate. Temporary holds and approval workflows are out of scope.

---

# 9. Technology Stack

| Component | Technology | Justification |
| --- | --- | --- |
| Backend | Go | Simple concurrency model and efficient API development |
| API | REST | Simple client integration and standard HTTP semantics |
| Database | PostgreSQL | Transactions, range types, GiST indexes, exclusion constraints |
| Database Access | GORM | Store port over the db/gorm provider with explicit hand-written SQL for the eligibility queries |
| Migrations | Goose | Numbered SQL migrations embedded in the binary |
| API Documentation | OpenAPI | Clear API contract |
| Observability | zerolog, Prometheus client_golang, and the OpenTelemetry Go SDK | Structured logging with a GORM SQL logger that records elapsed time and slow queries; HTTP and scheduler metrics registered by name; distributed tracing of the request, the booking service, and the store as §10.4 describes |
| Metrics | Prometheus | Operational metrics |
| Distributed Tracing | OpenTelemetry Go SDK, OTLP/HTTP | Specified in §10.4 and built for the HTTP, service, and store levels; local backend Jaeger over OTLP/HTTP, deployment backend set by OTEL_EXPORTER_OTLP_ENDPOINT |
| Visualization | Grafana | Metrics and operational dashboards |
| Packaging | Docker | Reproducible execution environment |

PostgreSQL is particularly important because it provides native mechanisms for preventing overlapping resource allocations.

---

# 10. Observability

Observability is implemented today through structured logs, Prometheus metrics, and distributed traces.

Distributed tracing is built as §10.4 specifies, from the HTTP request through the booking service to the store. The per-statement SQL spans that section's span model describes are the one level still missing, and `docs/todo.md` tracks them.

## 10.1 Logging

The application logs through `zerolog`, using the logger that `log.NewLogger(level)` builds: a parsed level falling back to debug on an invalid value, UTC RFC3339 timestamps, and no colour, so containers and log collectors stay readable.

Record important business events:

- Appointment booking requested.
- Availability check completed.
- Resource allocation attempted.
- Appointment confirmed.
- Booking rejected due to conflict.
- Appointment cancelled.
- Database transaction failed.

Log where the information is worth having later: an error, a branch that rarely runs, or a decision that changed the outcome. Do not log the routine expected path, a successful read or an ordinary validation reject, because the metric counters in §10.2 already record volume and one line per request buries the rare events that matter.

Log at `Debug` while the layer is still moving, and emit exactly one `Error` at the layer that stops. The conflict path shows both halves: the service logs each losing pair at `Debug` while alternatives remain, and `fail` logs the escaped error at `Error`; `docs/patterns.md` §2 names both call sites.

The mechanics (the per-function log object and its `func` field, the level matrix, the message rules, the secrets rule, and the database logger) are specified in `docs/patterns.md` §2, which is what the coding agent follows and what directs it to log at the point where an error is caught, not at the top of the stack.

Each per-function logger in `internal/scheduler/service/service.go`, `internal/scheduler/model/store.go`, and the `fail` helper of `internal/scheduler/huma.go` is built with `tracing.WithTrace(ctx, logger)`, so its lines carry the active span's `trace_id` and `span_id`.
A context that carries no span returns the logger unchanged, which is what keeps the no-op path, the tests, and the OpenAPI generator logging exactly as they did before tracing.

## 10.2 Metrics

Every family is built with `metrics.Namespace("keyloop").Component(...)`, so names follow `keyloop_<component>_<name>`. Registration lives in one `var` block per package: `internal/scheduler/metrics.go` for the HTTP layer, `internal/scheduler/service/metrics.go` for the booking service.

| Metric | Labels | Notes |
| --- | --- | --- |
| `keyloop_http_requests_total` | `operation`, `method`, `status` | Counter per registered Huma operation. |
| `keyloop_http_request_duration_seconds` | `operation`, `method`, `status` | Histogram of handler latency. |
| `keyloop_http_requests_in_flight` | none | Gauge of requests the server is serving. |
| `keyloop_scheduler_appointments_total` | `result`, `reason` | `result` in `success`, `failure`. |
| `keyloop_scheduler_availability_checks_total` | `available` | `available` in `true`, `false`. |
| `keyloop_scheduler_cancellations_total` | `result` | `result` in `success`, `failure`. |
| `keyloop_scheduler_allocation_search_duration_seconds` | `lookup` | `lookup` in `technician`, `bay`. |

The `reason` label of `keyloop_scheduler_appointments_total` is a closed classification of the error `CreateAppointment` returns:

```
success
invalid_input
conflict
not_found
no_eligible_technician
no_eligible_bay
outside_operating_hours
vehicle_customer_mismatch
internal
```

These metrics provide insight into:

- Booking outcome, split by the domain reason a booking failed.
- Availability decisions: how many checks found a slot free and how many did not.
- Cancellation outcomes.
- Eligibility-lookup latency for technicians and for service bays.
- HTTP traffic, handler latency, and how many requests are in flight.

Every metric above is as-built. The `operation` label of the HTTP metrics carries the Huma `OperationID`, and the `keyloop.operation` attribute of the server span in §10.4 carries the same value, so traces and metrics join on it.

## 10.3 Instrumentation In Code (As Built)

This subsection describes the instrumentation that exists today.

Four places in the code carry the instrumentation described above.

HTTP metrics are registered in `internal/scheduler/metrics.go`. A Huma middleware records rate and duration for every registered operation, and a second middleware tracks the in-flight gauge for the whole lifetime of a request.

Scheduler business counters and the eligibility-lookup histogram live in `internal/scheduler/service/metrics.go`. The `reason` label of `keyloop_scheduler_appointments_total` takes one of `success`, `invalid_input`, `conflict`, `not_found`, `no_eligible_technician`, `no_eligible_bay`, `outside_operating_hours`, `vehicle_customer_mismatch`, or `internal`. Classification runs on `errors.Is` over the domain sentinels, so a wrapped error is classified like the sentinel and an unclassifiable failure is recorded as `internal` instead of dropped.

SQL statements are logged by the database logger built with `db/gorm.NewLogger`. It records `elapsed`, `sql`, and `rows` per statement, and emits a slow-query message when `elapsed` exceeds the configured threshold set by `WithSlowThreshold`.

Distributed tracing is built. `tracing.Middleware` starts the server span, the Huma middleware in `internal/scheduler/tracing.go` renames and annotates it, and the spanned `Booking` and `GormStore` methods start the service and store spans their contexts carry; §10.4 describes the model.

## 10.4 Distributed Tracing

Distributed tracing is implemented for the HTTP layer, the booking service, and the store, and the spans leave the process over OTLP/HTTP; the per-statement SQL spans described below are the one level that remains open and is tracked in `docs/todo.md`.

The design is OpenTelemetry end to end: the service produces spans through the OpenTelemetry Go SDK and exports them over OTLP/HTTP, so the backend is a configuration choice rather than a code change.

### Backend

Locally, tracing targets Jaeger all-in-one, which accepts OTLP/HTTP on port 4318 and serves its own trace UI on port 16686, so one process needs no separate collector. That container is part of the `make up` stack.

In deployment the exporter endpoint comes from `OTEL_EXPORTER_OTLP_ENDPOINT`, so the same binary ships spans to Jaeger, Tempo, or any other OTLP-compatible backend without a rebuild.

This is why the design names OTLP rather than a vendor: the local and deployed backends differ, the instrumentation does not.

The service identifies itself as `keyloop` through `service.name`, overridable with `OTEL_SERVICE_NAME`.

### Span Model

One HTTP request produces one trace; `/health` and `/metrics` are the exception, filtered out before a span starts because infrastructure polls them on a timer rather than a user asking for something.

That trace has four levels: a server span for the request, a span for each service operation on the booking path, a span for each store call on that path, and one span per SQL statement.

The service and store levels cover the booking critical path and nothing else: `Booking.CheckAvailability`, `Booking.CreateAppointment`, and `Booking.CancelAppointment`, plus the four `GormStore` methods they call where latency varies or concurrent bookings contend, `FindEligibleTechnicians`, `FindEligibleServiceBays`, `GormStore.CreateAppointment`, and `GormStore.CancelAppointment`.

A cheap single-row read or a short list is not spanned on purpose, because a span whose duration is always about the same adds noise without adding an answer, and a reader of the code should see a span and conclude the call is worth timing.

Not spanning a method does not disconnect it: every per-function logger is still built with `tracing.WithTrace`, so a `Debug` line from `GormStore.GetCustomer` carries the `trace_id` of the booking that issued it.

The levels nest by carrying the context: a store call is a child of the service operation that issued it, and a statement is a child of the store call.

The granularity is deliberate, because four levels answer the question the latency histogram poses but cannot settle: whether the time went to the request, the business logic, the eligibility query, or one SQL statement.

Service and store span names are the receiver-qualified Go function name, the same string the logger puts in its `func` field, so a span and its log lines are found by the same word.

The server span is named `{method} {route}` instead, and carries the Huma `OperationID` as a span attribute, which is the value the HTTP metrics use in their `operation` label, so traces and metrics join on that value rather than on a name.

The exact span names and the attributes each level carries are in the code rather than in a plan: `tracing/` builds the provider and the server-span middleware, `internal/scheduler/tracing.go` renames and annotates the server span, and the spanned `Booking` methods in `internal/scheduler/service/service.go` and the spanned `GormStore` methods in `internal/scheduler/model/store.go` start their own. `docs/todo.md` covers only the statement-level spans that remain.

### Sampling

Sampling is parent-based with a trace-ID ratio: the root decision is taken once per trace and every child inherits it, so a sampled trace is never half recorded.

The ratio is `1.0` locally, because a single-request walkthrough should never silently disappear, and is set per environment through the standard `OTEL_TRACES_SAMPLER_ARG` variable.

Head sampling keeps cost predictable and constant per request; if tail sampling is ever wanted to retain traces that ended in a fault, it belongs in a collector and does not change this service.

### Propagation

The service installs the W3C `TraceContext` propagator, extracting `traceparent` and `tracestate` on inbound requests.

Any future outbound call, such as the event publisher in §13.4, injects the same context, so a trace continues across a process boundary instead of restarting on the other side.

### Correlation With Logs And Metrics

Every log line written inside a span carries that span's `trace_id` and `span_id`, which is what makes the three signals one story about one request rather than three parallel ones.

The failure rule of §10.1 and §10.2 carries over: an expected domain outcome, a conflict included, is not a fault for the trace either, and it is recorded on the span neither as an error nor as an event.

What such an outcome leaves behind is the span itself, its attributes, its children, and its duration, and the store level and the service level decide it with one exported predicate, `model.IsDomainError`, over the sentinels of `internal/scheduler/model`, so the two cannot disagree about where business ends and a fault begins.

Only an unclassified failure marks a service or store span as failed, and it does so with a fixed status description, `internal error`, plus an `error.type` attribute holding the Go type of the error.

The message is deliberately absent, because an unclassified failure at these levels is a driver error and `db/gorm` documents that pgx echoes the connection string in a parse error.

`docs/patterns.md` §2 forbids that text in an output, and the export to whatever backend `OTEL_EXPORTER_OTLP_ENDPOINT` names would be a second exit for it with no redaction, so the trace is the index and the log is the detail: the span classifies the failure, and the log line the faulting layer wrote carries the message under the same `trace_id`.

### Export And Shutdown

Spans leave the process through a batch span processor with a bounded queue, so an unresponsive backend costs dropped spans rather than stalled requests.

The provider is shut down with a bounded timeout when the server stops, so the last batch is flushed instead of vanishing with the process.

### The No-Collector Guarantee

When `OTEL_EXPORTER_OTLP_ENDPOINT` is unset, `tracing.Setup` builds no exporter and installs no tracer provider, so the process keeps its default non-recording one and never dials a collector.

The consequence is a hard rule: `make test`, `make harness`, `make openapi`, and `go build ./...` must keep passing with no collector running, no network access, and no new `make` target, because tracing must never become a prerequisite of the test flow.

### Dependency Note

Adding the OpenTelemetry modules is the exception to the "do not add a dependency for a one-line helper" rule in `docs/patterns.md` §8: tracing is a cross-cutting concern and the SDK cannot be hand-rolled.

## 10.5 Alerts

Potential alerts:

- Elevated booking failure rate.
- Increased database transaction latency.
- High resource allocation conflict rate.
- Database connectivity failures.
- Availability queries exceeding latency thresholds.

---

# 11. Business Rules and Assumptions

The challenge does not specify every real-world scheduling rule. The following assumptions define the initial implementation.

| Topic | Assumption |
| --- | --- |
| Service duration | Fixed per service type |
| Technician qualification | A technician can have multiple qualifications |
| Technician dealership | Each technician belongs to one dealership |
| Bay compatibility | Each bay supports configured service types |
| Dealership hours | Defined independently per dealership |
| Technician schedule | Independent recurring working schedule |
| Bay schedule | Independent recurring operating schedule |
| Exceptions | Temporary unavailable intervals |
| Appointment duration | Calculated by backend |
| Appointment confirmation | Immediate upon successful allocation |
| Resource allocation | Exactly one technician and one bay |
| Scheduling intervals | Half-open intervals |
| Timezone | Dealership-local schedule, UTC appointment timestamps |
| Booking conflicts | Rejected or retried with another resource |
| Cancellation | Releases resources transactionally |

## 11.1 Important Unresolved Business Questions

The following questions should be clarified with the business:

1. Can service duration depend on vehicle make and model?
2. Can a service require multiple technicians?
3. Can a service require multiple ServiceBays?
4. Can technicians work at multiple dealerships?
5. Should lunch breaks be represented as schedule gaps or availability exceptions?
6. Can dealerships have overnight operating hours?
7. Are holidays and exceptional dealership closures supported?
8. Can customers request a specific technician or ServiceBay?
9. Should unavailable appointments produce alternative time suggestions?
10. What happens when a technician becomes unavailable after appointments are confirmed?

These questions may influence future schema and scheduling changes.

---

# 12. Corner Cases and Failure Handling

| Scenario | Expected Behavior |
| --- | --- |
| No qualified technician | Reject booking |
| No compatible ServiceBay | Reject booking |
| Technician available, bay unavailable | Reject booking |
| Bay available, technician unavailable | Reject booking |
| Resource becomes occupied during booking | Transaction fails or retries |
| Technician qualification expires | Technician becomes ineligible |
| Technician annual leave | Exclude unavailable interval |
| Bay maintenance | Exclude unavailable interval |
| Appointment overlaps existing allocation | Database rejects allocation |
| Appointment starts outside dealership hours | Reject booking |
| Appointment ends after closing | Reject booking |
| Appointment duration is invalid | Reject request |
| Two simultaneous requests | Only one conflicting allocation succeeds |
| Appointment cancellation | Release allocations |
| Schedule modified after booking | Preserve existing appointment and flag conflicts |

## 12.1 Schedule Modification

Recurring schedules and exceptions can change after appointments have already been confirmed.

The system must not silently invalidate existing appointments.

For example:

```
Existing appointment:
    09:00 - 10:00

Technician schedule updated:
    08:00 - 09:00

Result:
    Existing appointment remains confirmed.
    Schedule update should flag the conflict.
```

A future implementation can introduce a workflow for resolving affected appointments.

---

# 13. Scalability and Future Improvements

The initial architecture uses a modular monolith because the problem is relatively well-contained and requires strong transactional consistency.

The design nevertheless supports future extensions.

## 13.1 Stateless Application Instances

The backend does not rely on in-memory scheduling state.

Multiple application instances can process booking requests simultaneously.

PostgreSQL guarantees allocation consistency.

## 13.2 Availability Query Optimization

For larger datasets:

- Add indexes on resource ownership and schedules.
- Add GiST indexes for allocation time ranges.
- Limit availability searches to a bounded date range.
- Cache relatively static configuration where appropriate.
- Avoid precomputing and persisting all available time slots.

## 13.3 Advanced Scheduling

Future resource selection strategies may include:

- Least utilized technician.
- Best-fit scheduling.
- Workload balancing.
- Minimizing idle periods.
- Maximizing total appointment capacity.

## 13.4 Event-Driven Extensions

Notifications and external integrations can be introduced through domain events.

Example:

```
Appointment Confirmed
        |
        v
    Outbox Table
        |
        v
    Event Publisher
        |
        +---- Email Notification
        |
        +---- Customer Notification
        |
        +---- External Dealership Integration
```

The transactional outbox pattern ensures that appointment creation and event publication intent are persisted together.

This avoids losing notifications when a database transaction succeeds but an external message broker is temporarily unavailable.

---

# 14. GenAI Usage in the Design Phase

GenAI was used as a design and brainstorming assistant during the architecture phase.

Its contributions included:

### Domain Exploration

- Identifying relevant scheduling terminology.
- Exploring the distinction between dealership operating hours, technician schedules, and ServiceBay schedules.
- Identifying realistic operational exceptions such as technician leave and equipment maintenance.

### Architecture Exploration

- Evaluating modular monolith versus microservices.
- Exploring different resource allocation models.
- Comparing separate resource allocation tables with a unified resource allocation model.

### Data Modeling

- Exploring relational entities and relationships.
- Identifying the need for recurring schedules and availability exceptions.
- Evaluating PostgreSQL range types and exclusion constraints.

### Reliability Considerations

- Identifying race conditions in concurrent booking requests.
- Exploring atomic database transactions.
- Identifying idempotency requirements and failure scenarios.

### Human Validation

GenAI-generated suggestions were treated as proposals rather than authoritative design decisions.

The final architecture, assumptions, schema, and implementation details require validation through:

- Review of business requirements.
- Review of edge cases.

---

# 15. Implementation Roadmap

The implementation is divided into incremental stages.

| Stage | Deliverable |
| --- | --- |
| 1 | Domain entities and database schema: the Goose migration `migrations/00001_create_scheduler_schema.sql`, with `btree_gist`, every domain table, and the exclusion constraint on `resource_allocations` |
| 2 | Dealership and resource schedules: recurring weekday operating hours, technician shifts, and bay hours interpreted in the dealership timezone, plus availability exceptions |
| 3 | Resource eligibility and availability engine: the predicate-based SQL in `model.GormStore.FindEligibleTechnicians` and `FindEligibleServiceBays` |
| 4 | Booking workflow: `Booking.CreateAppointment` validating the domain relationships, deriving the end time and schedule window, then `GormStore.CreateAppointment` inserting the appointment and both allocations in one transaction, with the bounded candidate-pair retry on an exclusion-constraint conflict, and transactional cancellation |
| 5 | HTTP surface and OpenAPI: the Huma v2 routes in `internal/scheduler/huma.go`, domain sentinels mapped to statuses in `mapError`, and the generated `openapi/openapi.json` produced by `cmd/openapi` |
| 6 | Observability: the `log`, `metrics`, and `db` packages, the HTTP and scheduler metrics registered in `internal/scheduler/metrics.go` and `internal/scheduler/service/metrics.go`, the GORM SQL logger, and the Prometheus scrape configuration in `monitoring/` |
| 7 | Acceptance gate and packaging: the eight HTTP scenarios in `internal/harness` driven by `cmd/harness`, explicit seeding through `internal/seed` and `cmd/seed`, merged coverage in `cmd/covermerge`, and the Compose stack in `make up` |
| 8 | Distributed tracing per §10.4: the `tracing/` package, the `otelhttp` server span renamed and annotated by `internal/scheduler/tracing.go`, the `Booking.<Method>` service spans, the `GormStore.<Method>` store spans, `trace_id` and `span_id` on the per-function logger, and the Jaeger all-in-one service in the `make up` stack; the per-statement `db.query` spans are not built and are tracked in `docs/todo.md` |

Stages 1 to 7 are in the repository today, and stage 8 is in it apart from the per-statement SQL spans.

The trace therefore ends at the store call rather than at the SQL statement, and `docs/todo.md` tracks that missing level.
