-- Every shard runs this same schema. Data from M1 is not migrated: M2 starts from empty shards.
ALTER TABLE hazard_events DROP CONSTRAINT hazard_events_source_check;
ALTER TABLE hazard_events ADD CONSTRAINT hazard_events_source_check
  CHECK (source IN ('BMKG','PVMBG','SATELIT','SENSOR_PANTAI'));
ALTER TABLE hazard_events DROP CONSTRAINT hazard_events_hazard_type_check;
ALTER TABLE hazard_events ADD CONSTRAINT hazard_events_hazard_type_check
  CHECK (hazard_type IN ('SEISMIC','VOLCANIC','WILDFIRE','COASTAL'));
ALTER TABLE hazard_events ADD CONSTRAINT hazard_events_pair_check CHECK (
  (source = 'BMKG' AND hazard_type = 'SEISMIC') OR (source = 'PVMBG' AND hazard_type = 'VOLCANIC') OR
  (source = 'SATELIT' AND hazard_type = 'WILDFIRE') OR (source = 'SENSOR_PANTAI' AND hazard_type = 'COASTAL'));
-- applied_* is the Kafka position that last changed the row; older positions never overwrite it.
ALTER TABLE hazard_events
  ADD COLUMN applied_stream TEXT NOT NULL DEFAULT '',
  ADD COLUMN applied_offset BIGINT NOT NULL DEFAULT -1;
CREATE INDEX hazard_ingested_idx ON hazard_events (ingested_at, hazard_id);
CREATE INDEX hazard_source_ingested_idx ON hazard_events (source, ingested_at, hazard_id);

ALTER TABLE tsunami_warnings
  ADD COLUMN applied_stream TEXT NOT NULL DEFAULT '',
  ADD COLUMN applied_offset BIGINT NOT NULL DEFAULT -1;

DROP TABLE checkpoints;
DROP TABLE quarantine;

CREATE TABLE poll_positions (
  endpoint TEXT PRIMARY KEY,
  position TIMESTAMPTZ NOT NULL
);

INSERT INTO source_status (source, status) VALUES ('SATELIT','DOWN'), ('SENSOR_PANTAI','DOWN')
  ON CONFLICT (source) DO NOTHING;

CREATE TABLE unprocessed (
  message_id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  source TEXT NOT NULL,
  endpoint TEXT NOT NULL DEFAULT '',
  correlation_id TEXT NOT NULL DEFAULT '',
  hazard_id UUID,
  source_ref_id TEXT,
  received_at TIMESTAMPTZ NOT NULL,
  reason TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('retrying','parked','recovered')),
  retryable BOOLEAN NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 1 CHECK (attempts > 0),
  payload BYTEA NOT NULL,
  payload_size BIGINT NOT NULL CHECK (payload_size >= 0),
  payload_sha256 TEXT NOT NULL,
  payload_truncated BOOLEAN NOT NULL DEFAULT false,
  applied_stream TEXT NOT NULL DEFAULT '',
  applied_offset BIGINT NOT NULL DEFAULT -1,
  first_failed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  next_attempt_at TIMESTAMPTZ,
  claimed_until TIMESTAMPTZ,
  resolved_at TIMESTAMPTZ
);
CREATE INDEX unprocessed_open_idx ON unprocessed (received_at, message_id) WHERE status <> 'recovered';
CREATE INDEX unprocessed_due_idx ON unprocessed (next_attempt_at) WHERE status = 'retrying';
CREATE INDEX unprocessed_hazard_idx ON unprocessed (hazard_id, received_at) WHERE status = 'retrying';

-- A held hazard accepts changes only from its blocking unprocessed message.
CREATE TABLE held_keys (
  hazard_id UUID PRIMARY KEY,
  message_id TEXT NOT NULL,
  held_since TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE field_reports (
  report_id UUID PRIMARY KEY,
  client_id TEXT NOT NULL,
  received_at TIMESTAMPTZ NOT NULL,
  stored_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  correlation_id TEXT NOT NULL DEFAULT '',
  payload JSONB NOT NULL,
  content_sha256 TEXT NOT NULL
);
