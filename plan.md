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
| Reliability | Atomic booking operations and idempotent requests |
| Scalability | Stateless application instances and PostgreSQL |
| Performance | Indexed scheduling queries and bounded availability searches |
| Maintainability | Modular architecture and clear domain boundaries |
| Observability | Structured logging, metrics, and distributed tracing |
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
                   +----------------------+
                   |       REST API       |
                   |                      |
                   | Request Validation   |
                   | HTTP Responses       |
                   +----------------------+
                              |
                              v
             +------------------------------------+
             |         Application Layer         |
             |                                    |
             |       Booking Orchestrator        |
             +------------------------------------+
                              |
                 +------------+------------+
                 |                         |
                 v                         v
       +--------------------+    +--------------------+
       | Availability Engine|    | Booking Manager    |
       |                    |    |                    |
       | Resource Eligibility|   | Resource Allocation|
       | Schedule Evaluation|    | Transaction Control|
       | Conflict Detection |    | Appointment Create |
       +--------------------+    +--------------------+
                 |                         |
                 +------------+------------+
                              |
                              v
                   +----------------------+
                   |      PostgreSQL      |
                   |                      |
                   | Business Entities    |
                   | Schedules             |
                   | Availability Blocks   |
                   | Appointments          |
                   | Resource Allocations  |
                   |                      |
                   | Exclusion Constraints |
                   +----------------------+

       Cross-cutting concerns:
       Structured Logging | Metrics | Distributed Tracing
```

## 4.2 Component Responsibilities

### REST API

Responsible for:

- Exposing booking endpoints.
- Validating request structure.
- Mapping application errors to HTTP responses.
- Returning appointment information.

### Booking Orchestrator

Coordinates the booking workflow.

Responsibilities:

- Validate business relationships.
- Determine service duration.
- Request eligible and available resources.
- Invoke the booking transaction.
- Return the final booking result.

### Availability Engine

Responsible for calculating resource availability.

It performs two separate operations:

1. Eligibility evaluation.
2. Time-based availability evaluation.

It does not guarantee that a resource remains available after the calculation.

The database remains the final authority on resource allocation.

### Booking Manager

Responsible for:

- Starting database transactions.
- Selecting candidate resources.
- Creating appointment records.
- Creating resource allocations.
- Handling allocation conflicts.
- Committing or rolling back transactions.

### PostgreSQL

Stores all persistent domain information and enforces critical scheduling invariants.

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
+-------------------------+
| Validate Request        |
|                         |
| - Customer exists       |
| - Vehicle belongs to    |
|   customer              |
| - Dealership exists     |
| - Service exists        |
+-------------------------+
   |
   v
+-------------------------+
| Calculate Duration      |
|                         |
| End = Start + Duration  |
+-------------------------+
   |
   v
+-------------------------+
| Availability Engine     |
+-------------------------+
   |
   +--------------------------+
   |                          |
   v                          v
Check Technician         Check ServiceBay
Eligibility              Compatibility
   |                          |
   v                          v
Check Working            Check Working
Schedule                 Schedule
   |                          |
   v                          v
Subtract Exceptions     Subtract Exceptions
   |                          |
   v                          v
Subtract Existing       Subtract Existing
Allocations             Allocations
   |                          |
   +------------+-------------+
                |
                v
       Available resource pair?
                |
           +----+----+
           |         |
          No        Yes
           |         |
           v         v
       HTTP 409   Begin Transaction
                      |
                      v
              Select candidate pair
                      |
                      v
              Create Appointment
                      |
                      v
              Allocate Technician
                      |
                      v
              Allocate ServiceBay
                      |
                      v
                   COMMIT
                      |
                      v
                  HTTP 201
```

## 6.4 Booking Sequence Diagram

The diagram shows the message flow of a successful booking and the conflict path.

```mermaid
sequenceDiagram
    participant Client
    participant API as REST API
    participant Orchestrator as Booking Orchestrator
    participant Engine as Availability Engine
    participant Manager as Booking Manager
    participant DB as PostgreSQL

    Client->>API: POST /appointments
    API->>DB: Check customer, vehicle, dealership, service type
    DB-->>API: All records exist
    API->>Orchestrator: Validated booking request
    Orchestrator->>DB: Read service duration
    DB-->>Orchestrator: Duration in minutes
    Orchestrator->>Orchestrator: Derive end time from start time and duration
    Orchestrator->>Engine: Find available resource pair
    Engine->>DB: Read schedules, exceptions, existing allocations
    DB-->>Engine: Candidate rows
    Engine-->>Orchestrator: Eligible technician and compatible bay
    alt No candidate pair
        Orchestrator-->>API: No available resource pair
        API-->>Client: HTTP 409
    else Candidate pair found
        Orchestrator->>Manager: Book with candidate pair
        Manager->>DB: BEGIN
        Manager->>DB: INSERT appointment
        Manager->>DB: INSERT technician allocation
        Manager->>DB: INSERT bay allocation
        alt Allocations accepted
            Manager->>DB: COMMIT
            DB-->>Manager: Committed
            Manager-->>Orchestrator: Confirmed appointment
            Orchestrator-->>API: Appointment and assigned resource ids
            API-->>Client: HTTP 201
        else Exclusion constraint violation
            DB-->>Manager: Overlapping allocation rejected
            Manager->>DB: ROLLBACK
            Manager-->>Orchestrator: Conflict, bounded retry with next candidate pair
            Orchestrator->>Engine: Find another available resource pair
            Engine-->>Orchestrator: Next candidate pair or none
            Orchestrator-->>API: Scheduling conflict after bounded retries
            API-->>Client: HTTP 409
        end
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

## 7.4 Idempotency

The booking endpoint should support an `Idempotency-Key` header.

This prevents duplicate appointments when a client retries a request because of a network timeout.

The server stores the key and its resulting response in the same transaction as the booking.

A repeated request with the same key returns the original result rather than creating another appointment.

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
| Database Access | pgx / sqlc | Explicit SQL and predictable database behavior |
| Testing | Go testing | Standard testing framework |
| Integration Testing | Testcontainers | Real PostgreSQL environment for integration tests |
| API Documentation | OpenAPI | Clear API contract |
| Observability | OpenTelemetry | Standardized instrumentation |
| Metrics | Prometheus | Operational metrics |
| Visualization | Grafana | Metrics and operational dashboards |
| Packaging | Docker | Reproducible execution environment |

PostgreSQL is particularly important because it provides native mechanisms for preventing overlapping resource allocations.

---

# 10. Observability

Observability is implemented through structured logs, metrics, and distributed tracing.

## 10.1 Logging

Record important business events:

- Appointment booking requested.
- Availability check completed.
- Resource allocation attempted.
- Appointment confirmed.
- Booking rejected due to conflict.
- Appointment cancelled.
- Database transaction failed.

Each request should include a correlation ID.

Avoid logging sensitive customer information unnecessarily.

## 10.2 Metrics

Suggested metrics:

```
appointment_booking_total{
    status="confirmed"
}

appointment_booking_total{
    status="conflict"
}

appointment_booking_duration_seconds

appointment_availability_check_duration_seconds

appointment_resource_allocation_conflicts_total

appointment_transaction_failures_total
```

These metrics provide insight into:

- Booking success rate.
- Booking latency.
- Availability query performance.
- Resource contention.
- Database transaction failures.

## 10.3 Distributed Tracing

Use OpenTelemetry to trace:

```
HTTP Request
    |
    v
Booking Orchestrator
    |
    v
Availability Engine
    |
    +---- Technician Query
    |
    +---- ServiceBay Query
    |
    v
Booking Manager
    |
    v
PostgreSQL Transaction
```

This helps identify performance bottlenecks and scheduling failures.

## 10.4 Alerts

Potential alerts:

- Elevated booking failure rate.
- Increased database transaction latency.
- High resource allocation conflict rate.
- Database connectivity failures.
- Availability queries exceeding latency thresholds.

---

# 11. Testing Strategy

Testing should focus particularly on scheduling correctness and concurrency.

## 11.1 Unit Tests

| Test | Expected Result |
| --- | --- |
| Calculate service end time | Correct duration |
| Technician has required qualification | Eligible |
| Technician lacks qualification | Ineligible |
| Bay supports service | Eligible |
| Bay does not support service | Ineligible |
| Appointment outside working hours | Unavailable |
| Appointment overlaps exception | Unavailable |
| Appointment exceeds working interval | Unavailable |
| Adjacent intervals | No conflict |
| Overlapping intervals | Conflict |

## 11.2 Integration Tests

Use a real PostgreSQL instance.

Test:

- Appointment creation.
- Resource allocation.
- Transaction rollback.
- Exclusion constraint enforcement.
- Appointment cancellation.
- Allocation release.
- Idempotent request handling.

## 11.3 Concurrency Tests

This is one of the most important test scenarios.

```
                 +----------------+
                 |   Test Runner  |
                 +----------------+
                         |
             +-----------+-----------+
             |                       |
             v                       v
        Request A               Request B
             |                       |
             +-----------+-----------+
                         |
                         v
                  PostgreSQL
                         |
                         v
              Same Technician + Bay
                         |
                +--------+--------+
                |                 |
                v                 v
             SUCCESS           CONFLICT
```

Execute multiple concurrent booking requests for the same resource and overlapping interval.

Expected result:

- Exactly one booking succeeds.
- All other conflicting requests fail.
- No partial appointment or resource allocations remain.

Also test concurrent requests that use different resources to ensure they can succeed independently.

---

# 12. Business Rules and Assumptions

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

## 12.1 Important Unresolved Business Questions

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

# 13. Corner Cases and Failure Handling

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
| Client retries after timeout | Return original result using idempotency key |
| Appointment cancellation | Release allocations |
| Schedule modified after booking | Preserve existing appointment and flag conflicts |

## 13.1 Schedule Modification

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

# 14. Scalability and Future Improvements

The initial architecture uses a modular monolith because the problem is relatively well-contained and requires strong transactional consistency.

The design nevertheless supports future extensions.

## 14.1 Stateless Application Instances

The backend does not rely on in-memory scheduling state.

Multiple application instances can process booking requests simultaneously.

PostgreSQL guarantees allocation consistency.

## 14.2 Availability Query Optimization

For larger datasets:

- Add indexes on resource ownership and schedules.
- Add GiST indexes for allocation time ranges.
- Limit availability searches to a bounded date range.
- Cache relatively static configuration where appropriate.
- Avoid precomputing and persisting all available time slots.

## 14.3 Advanced Scheduling

Future resource selection strategies may include:

- Least utilized technician.
- Best-fit scheduling.
- Workload balancing.
- Minimizing idle periods.
- Maximizing total appointment capacity.

## 14.4 Event-Driven Extensions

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

# 15. GenAI Usage in the Design Phase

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
- SQL and application-level testing.
- Concurrency testing.
- Manual verification of database constraints.
- Review of edge cases.

---

# 16. Implementation Roadmap

The implementation is divided into incremental stages.

| Stage | Deliverable |
| --- | --- |
| 1 | Domain entities and database schema |
| 2 | Dealership and resource schedules |
| 3 | Resource eligibility and availability engine |
| 4 |  |
