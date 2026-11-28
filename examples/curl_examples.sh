#!/usr/bin/env bash
# ==============================================================================
# Unified Service Scheduler - cURL Examples & End-to-End API Walkthrough
# ==============================================================================
# This script demonstrates all REST API endpoints for the Unified Service Scheduler.
#
# Seeded Test Entities & UUIDs (from scheduler/seed.go):
#   - Dealership ID:    11111111-1111-1111-1111-111111111111 (Berlin Central Dealership, Europe/Berlin)
#   - Service Types:    Oil Change (22222222-2222-2222-2222-222222222221, 30m)
#                      Brake Inspection (22222222-2222-2222-2222-222222222222, 45m)
#   - Customer ID:      33333333-3333-3333-3333-333333333331 (Alice Smith)
#   - Vehicle ID:       44444444-4444-4444-4444-444444444441 (B-AB-1234, Alice's vehicle)
#
# Operating Hours:
#   - Monday - Friday: 08:00 - 18:00 Europe/Berlin time.
#   - Note on URL encoding: In query parameters (like /availability), the '+' in RFC3339
#     timestamps (e.g. 2026-06-03T10:00:00+02:00) MUST be percent-encoded as %2B.
#     If sent unencoded as a literal '+', standard HTTP parsers treat it as a space,
#     resulting in a timestamp parsing error and a 400 Bad Request response.
# ==============================================================================

set -euo pipefail

BASE_URL="${SERVER_URL:-http://localhost:8080}"

dealership_id="11111111-1111-1111-1111-111111111111"
service_type_id="22222222-2222-2222-2222-222222222221"
customer_id="33333333-3333-3333-3333-333333333331"
vehicle_id="44444444-4444-4444-4444-444444444441"

# Compute a valid future weekday slot (e.g. 14 days ahead at 11:00 AM Europe/Berlin)
# Using python3 to robustly calculate a future datetime
start_time=$(python3 -c '
import datetime, zoneinfo
tz = zoneinfo.ZoneInfo("Europe/Berlin")
target = datetime.datetime.now(tz) + datetime.timedelta(days=14)
while target.weekday() >= 5: # Skip weekends
    target += datetime.timedelta(days=1)
target = target.replace(hour=11, minute=0, second=0, microsecond=0)
print(target.isoformat())
')

# Percent-encode the start time '+' as '%2B' for query parameters
start_time_encoded=$(python3 -c "import urllib.parse; print(urllib.parse.quote('''$start_time'''))")

echo "=================================================="
echo "1. Health Check"
echo "=================================================="
curl -sS -w '\nHTTP %{http_code}\n' "${BASE_URL}/health"

echo "=================================================="
echo "2. List Dealerships"
echo "=================================================="
curl -sS -w '\nHTTP %{http_code}\n' "${BASE_URL}/dealerships"

echo "=================================================="
echo "3. List Service Types"
echo "=================================================="
curl -sS -w '\nHTTP %{http_code}\n' "${BASE_URL}/service-types"

echo "=================================================="
echo "4. Check Availability (with properly encoded + in RFC3339)"
echo "=================================================="
echo "Query URL: ${BASE_URL}/availability?dealershipId=${dealership_id}&serviceTypeId=${service_type_id}&startTime=${start_time_encoded}"
curl -sS -w '\nHTTP %{http_code}\n' "${BASE_URL}/availability?dealershipId=${dealership_id}&serviceTypeId=${service_type_id}&startTime=${start_time_encoded}"

echo "=================================================="
echo "5. Create Appointment (Booking Slot)"
echo "=================================================="
payload=$(cat <<EOF
{
  "dealershipId": "${dealership_id}",
  "customerId": "${customer_id}",
  "vehicleId": "${vehicle_id}",
  "serviceTypeId": "${service_type_id}",
  "startTime": "${start_time}"
}
EOF
)

response=$(curl -sS -w '\nHTTP %{http_code}\n' -X POST "${BASE_URL}/appointments" \
  -H "Content-Type: application/json" \
  -d "$payload")

echo "$response"

# Extract appointment ID without requiring jq (using python3 or sed)
appointment_id=$(echo "$response" | head -n -1 | python3 -c '
import sys, json
try:
    data = json.load(sys.stdin)
    print(data.get("id", ""))
except Exception:
    print("")
')

echo "Extracted Appointment ID: ${appointment_id}"

if [ -z "${appointment_id}" ]; then
    echo "Error: Failed to extract appointment ID from create response."
    exit 1
fi

echo "=================================================="
echo "6. Fetch Appointment by ID"
echo "=================================================="
curl -sS -w '\nHTTP %{http_code}\n' "${BASE_URL}/appointments/${appointment_id}"

echo "=================================================="
echo "7. List Appointments Filtered by Customer ID"
echo "=================================================="
curl -sS -w '\nHTTP %{http_code}\n' "${BASE_URL}/appointments?customerId=${customer_id}"

echo "=================================================="
echo "8. Demonstrate Conflict (Attempting to book the SAME slot twice -> 409)"
echo "=================================================="
curl -sS -w '\nHTTP %{http_code}\n' -X POST "${BASE_URL}/appointments" \
  -H "Content-Type: application/json" \
  -d "$payload"

echo "=================================================="
echo "9. Cancel Appointment"
echo "=================================================="
curl -sS -w '\nHTTP %{http_code}\n' -X PATCH "${BASE_URL}/appointments/${appointment_id}/cancel"

echo "=================================================="
echo "10. Re-book Released Slot (Proves allocations were released -> 201)"
echo "=================================================="
curl -sS -w '\nHTTP %{http_code}\n' -X POST "${BASE_URL}/appointments" \
  -H "Content-Type: application/json" \
  -d "$payload"

echo "=================================================="
echo "All cURL examples completed successfully!"
echo "=================================================="
