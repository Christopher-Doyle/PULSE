-- 0001_init: baseline schema.
-- Timestamps are INTEGER milliseconds since the Unix epoch, always UTC.
-- Externally visible identifiers are random UUIDs stored as TEXT.

CREATE TABLE owner (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    username      TEXT    NOT NULL,
    password_hash TEXT    NOT NULL,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);

CREATE TABLE session (
    id_hash      TEXT    PRIMARY KEY,
    kind         TEXT    NOT NULL CHECK (kind IN ('owner', 'demo')),
    csrf_token   TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL
);
CREATE INDEX session_expires_idx ON session (expires_at);

CREATE TABLE device (
    id                  TEXT    PRIMARY KEY,
    label               TEXT    NOT NULL,
    token_hash          TEXT    NOT NULL UNIQUE,
    platform            TEXT    NOT NULL DEFAULT '',
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL,
    last_seen           INTEGER,
    status              TEXT    NOT NULL DEFAULT 'starting'
                        CHECK (status IN ('starting', 'healthy', 'degraded', 'offline')),
    sample_interval_sec INTEGER NOT NULL DEFAULT 5 CHECK (sample_interval_sec BETWEEN 1 AND 60),
    synthetic           INTEGER NOT NULL DEFAULT 0 CHECK (synthetic IN (0, 1))
);
CREATE INDEX device_last_seen_idx ON device (last_seen);

CREATE TABLE registration_token (
    id         TEXT    PRIMARY KEY,
    token_hash TEXT    NOT NULL UNIQUE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER,
    device_id  TEXT    REFERENCES device (id) ON DELETE SET NULL
);
CREATE INDEX registration_token_device_idx ON registration_token (device_id);

CREATE TABLE metric_definition (
    name        TEXT PRIMARY KEY,
    unit        TEXT NOT NULL,
    type        TEXT NOT NULL CHECK (type IN ('gauge', 'counter')),
    description TEXT NOT NULL,
    min_value   REAL,
    max_value   REAL
);

-- Raw samples. The primary key is the idempotency key (device, metric, time, seq).
CREATE TABLE metric_sample (
    device_id   TEXT    NOT NULL REFERENCES device (id) ON DELETE CASCADE,
    metric      TEXT    NOT NULL REFERENCES metric_definition (name),
    observed_at INTEGER NOT NULL,
    seq         INTEGER NOT NULL CHECK (seq >= 0),
    value       REAL    NOT NULL,
    labels_json TEXT    NOT NULL DEFAULT '{}',
    PRIMARY KEY (device_id, metric, observed_at, seq)
) WITHOUT ROWID;
CREATE INDEX metric_sample_time_idx ON metric_sample (observed_at);
CREATE INDEX metric_sample_metric_idx ON metric_sample (metric);

-- Aggregated buckets: bucket_size is 60 (one minute) or 3600 (one hour) seconds.
CREATE TABLE metric_rollup (
    device_id    TEXT    NOT NULL REFERENCES device (id) ON DELETE CASCADE,
    metric       TEXT    NOT NULL REFERENCES metric_definition (name),
    bucket_size  INTEGER NOT NULL CHECK (bucket_size IN (60, 3600)),
    bucket_start INTEGER NOT NULL,
    avg          REAL    NOT NULL,
    min          REAL    NOT NULL,
    max          REAL    NOT NULL,
    count        INTEGER NOT NULL CHECK (count > 0),
    PRIMARY KEY (device_id, metric, bucket_size, bucket_start)
) WITHOUT ROWID;
CREATE INDEX metric_rollup_time_idx ON metric_rollup (bucket_size, bucket_start);
CREATE INDEX metric_rollup_metric_idx ON metric_rollup (metric);

CREATE TABLE service_target (
    id          TEXT    PRIMARY KEY,
    device_id   TEXT    NOT NULL REFERENCES device (id) ON DELETE CASCADE,
    name        TEXT    NOT NULL,
    url         TEXT    NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    timeout_ms  INTEGER NOT NULL DEFAULT 3000 CHECK (timeout_ms BETWEEN 100 AND 10000),
    allow_local INTEGER NOT NULL DEFAULT 0 CHECK (allow_local IN (0, 1)),
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    UNIQUE (device_id, url)
);
CREATE INDEX service_target_device_idx ON service_target (device_id);

CREATE TABLE health_check (
    id          TEXT    PRIMARY KEY,
    target_id   TEXT    NOT NULL REFERENCES service_target (id) ON DELETE CASCADE,
    observed_at INTEGER NOT NULL,
    seq         INTEGER NOT NULL CHECK (seq >= 0),
    success     INTEGER NOT NULL CHECK (success IN (0, 1)),
    status_code INTEGER,
    latency_ms  INTEGER,
    error       TEXT    NOT NULL DEFAULT '',
    UNIQUE (target_id, observed_at, seq)
);
CREATE INDEX health_check_time_idx ON health_check (observed_at);

-- A rule with a NULL device_id applies to every device.
CREATE TABLE alert_rule (
    id                 TEXT    PRIMARY KEY,
    name               TEXT    NOT NULL DEFAULT '',
    device_id          TEXT    REFERENCES device (id) ON DELETE CASCADE,
    metric             TEXT    NOT NULL REFERENCES metric_definition (name),
    op                 TEXT    NOT NULL CHECK (op IN ('>', '>=', '<', '<=')),
    threshold          REAL    NOT NULL,
    duration_sec       INTEGER NOT NULL DEFAULT 60 CHECK (duration_sec BETWEEN 0 AND 86400),
    clear_threshold    REAL    NOT NULL,
    clear_duration_sec INTEGER NOT NULL DEFAULT 30 CHECK (clear_duration_sec BETWEEN 0 AND 86400),
    cooldown_sec       INTEGER NOT NULL DEFAULT 300 CHECK (cooldown_sec BETWEEN 0 AND 86400),
    enabled            INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    version            INTEGER NOT NULL DEFAULT 1,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL
);
CREATE INDEX alert_rule_device_idx ON alert_rule (device_id);
CREATE INDEX alert_rule_metric_idx ON alert_rule (metric);

-- Durable evaluator state per (rule, device) so restarts do not lose progress.
CREATE TABLE alert_rule_state (
    rule_id          TEXT    NOT NULL REFERENCES alert_rule (id) ON DELETE CASCADE,
    device_id        TEXT    NOT NULL REFERENCES device (id) ON DELETE CASCADE,
    phase            TEXT    NOT NULL,
    phase_since      INTEGER,
    last_observed_at INTEGER,
    cooldown_until   INTEGER,
    alert_id         TEXT,
    PRIMARY KEY (rule_id, device_id)
);
CREATE INDEX alert_rule_state_device_idx ON alert_rule_state (device_id);

CREATE TABLE alert (
    id               TEXT    PRIMARY KEY,
    rule_id          TEXT    NOT NULL REFERENCES alert_rule (id) ON DELETE CASCADE,
    device_id        TEXT    NOT NULL REFERENCES device (id) ON DELETE CASCADE,
    state            TEXT    NOT NULL CHECK (state IN ('pending', 'firing', 'recovering', 'resolved')),
    started_at       INTEGER NOT NULL,
    fired_at         INTEGER,
    ended_at         INTEGER,
    last_observed_at INTEGER NOT NULL,
    last_value       REAL,
    peak_value       REAL,
    rule_snapshot    TEXT    NOT NULL,
    acknowledged_at  INTEGER,
    acknowledged_by  TEXT
);
CREATE INDEX alert_state_idx ON alert (state, started_at);
CREATE INDEX alert_device_idx ON alert (device_id, started_at);
CREATE INDEX alert_rule_idx ON alert (rule_id);

CREATE TABLE alert_event (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    alert_id   TEXT    NOT NULL REFERENCES alert (id) ON DELETE CASCADE,
    from_state TEXT,
    to_state   TEXT    NOT NULL,
    at         INTEGER NOT NULL,
    value      REAL
);
CREATE INDEX alert_event_alert_idx ON alert_event (alert_id, at);

CREATE TABLE agent_status (
    device_id       TEXT    PRIMARY KEY REFERENCES device (id) ON DELETE CASCADE,
    buffer_depth    INTEGER NOT NULL DEFAULT 0,
    dropped_samples INTEGER NOT NULL DEFAULT 0,
    send_errors     INTEGER NOT NULL DEFAULT 0,
    agent_version   TEXT    NOT NULL DEFAULT '',
    reported_state  TEXT    NOT NULL DEFAULT '',
    started_at      INTEGER,
    updated_at      INTEGER NOT NULL
);

-- Batch ledger for auditing retried uploads.
CREATE TABLE ingest_batch (
    device_id   TEXT    NOT NULL REFERENCES device (id) ON DELETE CASCADE,
    batch_id    TEXT    NOT NULL,
    received_at INTEGER NOT NULL,
    accepted    INTEGER NOT NULL,
    duplicates  INTEGER NOT NULL,
    PRIMARY KEY (device_id, batch_id)
);
CREATE INDEX ingest_batch_received_idx ON ingest_batch (received_at);

CREATE TABLE setting (
    key        TEXT    PRIMARY KEY,
    value      TEXT    NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE audit_event (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    at             INTEGER NOT NULL,
    actor          TEXT    NOT NULL,
    action         TEXT    NOT NULL,
    resource_id    TEXT    NOT NULL DEFAULT '',
    correlation_id TEXT    NOT NULL DEFAULT '',
    detail_json    TEXT    NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_event_at_idx ON audit_event (at);
