CREATE TABLE organizations (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('promotion', 'reception', 'immigration_center', 'scenic_operator')),
    time_zone TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE users (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    email TEXT NOT NULL COLLATE NOCASE UNIQUE,
    password_hash TEXT NOT NULL,
    display_name TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('promoter', 'reception_coordinator', 'immigration_officer', 'scenic_operator')),
    active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX users_organization_idx ON users(organization_id, active);

CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    created_at TEXT NOT NULL
);
CREATE INDEX sessions_expiry_idx ON sessions(expires_at) WHERE revoked_at IS NULL;

CREATE TABLE traveler_cases (
    id TEXT PRIMARY KEY,
    reference TEXT NOT NULL UNIQUE,
    origin_organization_id TEXT NOT NULL REFERENCES organizations(id),
    owner_organization_id TEXT NOT NULL REFERENCES organizations(id),
    traveler_name TEXT NOT NULL,
    passport_fingerprint TEXT NOT NULL,
    preferred_language TEXT NOT NULL,
    party_size INTEGER NOT NULL CHECK (party_size BETWEEN 1 AND 100),
    status TEXT NOT NULL CHECK (status IN ('lead', 'consent_pending', 'planning', 'arrival_ready', 'in_service', 'departure_pending', 'closed', 'escalated')),
    arrival_at TEXT NOT NULL,
    departure_at TEXT NOT NULL,
    contact_deadline TEXT NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX traveler_cases_owner_status_idx ON traveler_cases(owner_organization_id, status, updated_at DESC);
CREATE INDEX traveler_cases_origin_idx ON traveler_cases(origin_organization_id, created_at DESC);
CREATE INDEX traveler_cases_contact_deadline_idx ON traveler_cases(contact_deadline) WHERE status NOT IN ('closed', 'escalated');

CREATE TABLE consent_grants (
    id TEXT PRIMARY KEY,
    case_id TEXT NOT NULL REFERENCES traveler_cases(id) ON DELETE CASCADE,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    scope TEXT NOT NULL CHECK (scope IN ('passport_verification', 'itinerary_service', 'emergency_contact')),
    granted_by TEXT NOT NULL REFERENCES users(id),
    granted_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    version INTEGER NOT NULL DEFAULT 1,
    UNIQUE(case_id, organization_id, scope, granted_at)
);
CREATE INDEX consent_active_idx ON consent_grants(case_id, organization_id, scope, expires_at) WHERE revoked_at IS NULL;

CREATE TABLE service_points (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id),
    name TEXT NOT NULL,
    time_zone TEXT NOT NULL,
    opens_minute INTEGER NOT NULL CHECK (opens_minute BETWEEN 0 AND 1439),
    closes_minute INTEGER NOT NULL CHECK (closes_minute BETWEEN 0 AND 1439),
    capacity INTEGER NOT NULL CHECK (capacity > 0),
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    version INTEGER NOT NULL DEFAULT 1,
    UNIQUE(organization_id, name)
);

CREATE TABLE itinerary_segments (
    id TEXT PRIMARY KEY,
    case_id TEXT NOT NULL REFERENCES traveler_cases(id) ON DELETE CASCADE,
    service_point_id TEXT REFERENCES service_points(id),
    kind TEXT NOT NULL CHECK (kind IN ('arrival_transfer', 'accommodation', 'scenic_visit', 'departure')),
    status TEXT NOT NULL CHECK (status IN ('planned', 'confirmed', 'completed', 'cancelled')),
    starts_at TEXT NOT NULL,
    ends_at TEXT NOT NULL,
    capacity INTEGER NOT NULL CHECK (capacity > 0),
    external_ref TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(case_id, kind, starts_at)
);
CREATE INDEX itinerary_case_time_idx ON itinerary_segments(case_id, starts_at);
CREATE INDEX itinerary_point_time_idx ON itinerary_segments(service_point_id, starts_at, ends_at) WHERE status IN ('planned', 'confirmed');

CREATE TABLE service_requests (
    id TEXT PRIMARY KEY,
    case_id TEXT NOT NULL REFERENCES traveler_cases(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('ticketing', 'payment', 'lost_contact', 'itinerary_change')),
    status TEXT NOT NULL CHECK (status IN ('open', 'assigned', 'in_progress', 'resolved', 'escalated', 'failed')),
    channel TEXT NOT NULL,
    external_reference TEXT NOT NULL,
    assigned_organization_id TEXT REFERENCES organizations(id),
    due_at TEXT NOT NULL,
    resolved_at TEXT,
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(case_id, channel, external_reference)
);
CREATE INDEX requests_due_idx ON service_requests(status, due_at);
CREATE INDEX requests_assignee_idx ON service_requests(assigned_organization_id, status, updated_at DESC);

CREATE TABLE case_handoffs (
    id TEXT PRIMARY KEY,
    case_id TEXT NOT NULL REFERENCES traveler_cases(id) ON DELETE CASCADE,
    from_organization_id TEXT NOT NULL REFERENCES organizations(id),
    to_organization_id TEXT NOT NULL REFERENCES organizations(id),
    requested_by TEXT NOT NULL REFERENCES users(id),
    accepted_by TEXT REFERENCES users(id),
    status TEXT NOT NULL CHECK (status IN ('pending', 'accepted', 'rejected', 'expired')),
    expires_at TEXT NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX handoff_pending_case_idx ON case_handoffs(case_id) WHERE status = 'pending';
CREATE INDEX handoff_target_idx ON case_handoffs(to_organization_id, status, expires_at);

CREATE TABLE worker_jobs (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    object_id TEXT NOT NULL,
    payload TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'leased', 'completed', 'dead')),
    attempts INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL CHECK (max_attempts > 0),
    available_at TEXT NOT NULL,
    lease_owner TEXT NOT NULL DEFAULT '',
    lease_until TEXT,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX worker_jobs_active_idx ON worker_jobs(kind, object_id) WHERE status IN ('pending', 'leased');
CREATE INDEX worker_jobs_lease_idx ON worker_jobs(status, available_at, lease_until);

CREATE TABLE audit_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    actor_id TEXT NOT NULL,
    organization_id TEXT NOT NULL,
    object_type TEXT NOT NULL,
    object_id TEXT NOT NULL,
    action TEXT NOT NULL,
    result TEXT NOT NULL,
    request_id TEXT NOT NULL,
    metadata_json TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX audit_scope_idx ON audit_events(organization_id, object_type, object_id, id DESC);
CREATE INDEX audit_request_idx ON audit_events(request_id);

CREATE TABLE idempotency_keys (
    subject_id TEXT NOT NULL,
    method TEXT NOT NULL,
    path TEXT NOT NULL,
    key TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    response_status INTEGER NOT NULL,
    response_body BLOB NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    PRIMARY KEY(subject_id, method, path, key)
);
CREATE INDEX idempotency_expiry_idx ON idempotency_keys(expires_at);
