# Professional availability schedules

## API contract

The authenticated professional owns one current schedule at `/v1/professional/availability`.

- `GET` returns the current schedule and its numeric ETag; when no schedule exists it returns `schedule: null`, `version: 0`, and ETag `"0"`.
- `PUT` atomically replaces the timezone, weekly windows, and date-specific exceptions. It requires `If-Match`; use `If-Match: "0"` for first creation.
- An identical retry is idempotent and returns the current version without creating another audit event.
- A non-identical write with a stale version returns `409`; it never silently overwrites a newer schedule.
- `DELETE` pauses future availability, increments the version, and appends an audit event. It does not update, cancel, or rewrite existing bookings.

Example request:

```json
{
  "timezone": "Europe/Berlin",
  "weekly_windows": [
    {
      "service_area_id": "service-area-id",
      "weekday": 1,
      "start_time": "09:00",
      "end_time": "17:00"
    }
  ],
  "exceptions": [
    {
      "service_area_id": "service-area-id",
      "date": "2026-12-24",
      "start_time": "09:00",
      "end_time": "12:00",
      "type": "available"
    }
  ]
}
```

Weekday numbering is Sunday=0 through Saturday=6. Windows use local wall-clock time in the schedule's IANA timezone; each window is same-day and must have start before end. Overlapping windows for the same service area/day are rejected. Exceptions use local dates and the same timezone; overlapping exceptions for one service area/date are rejected. An `unavailable` exception overrides weekly availability; an `available` exception adds a one-date window outside the weekly pattern.

Exception wall times that are nonexistent or ambiguous during a DST transition are rejected. Recurring weekly windows remain wall-clock rules: a spring-forward gap has no instants, while a repeated fall-back hour follows the same local window for both occurrences.

Every referenced service area must be active, owned by the professional, and belong to an enabled market in which the professional has active membership. Booking creation rechecks those conditions. Once a versioned schedule exists it is authoritative; legacy one-off availability windows are used only for professionals without a schedule. Pausing a schedule therefore blocks future bookings and does not fall back to legacy windows.

Migration `075_professional_availability_schedules.sql` creates the current schedule and append-only audit ledger. Each successful state transition increments the version and writes its before/after snapshot in the same transaction.
