-- Finds an open row with the same bytes for the same hazard, so a refetched record is stored once.
CREATE INDEX unprocessed_hazard_payload_idx ON unprocessed (hazard_id, payload_sha256) WHERE status <> 'recovered';
