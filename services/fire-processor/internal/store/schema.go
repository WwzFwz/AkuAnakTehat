package store

// The schema is created at start. All fire state, the Kafka offset, and the outbox
// live in this one file, so one transaction moves all of them together.
const schemaSQL = `
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS detections(
  key TEXT PRIMARY KEY, satellite TEXT NOT NULL, minute INTEGER NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL,
  confidence TEXT NOT NULL, frp INTEGER NOT NULL, status TEXT NOT NULL, group_id INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS detections_by_group ON detections(group_id) WHERE group_id <> 0;
CREATE INDEX IF NOT EXISTS detections_by_minute ON detections(minute);
CREATE TABLE IF NOT EXISTS fire_groups(
  id INTEGER PRIMARY KEY, ref TEXT UNIQUE, min_minute INTEGER NOT NULL, max_minute INTEGER NOT NULL,
  size INTEGER NOT NULL, closed INTEGER NOT NULL, revision INTEGER NOT NULL, last_hash TEXT NOT NULL,
  last_payload BLOB, merged_into TEXT NOT NULL, fire_status TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS fire_groups_open ON fire_groups(closed) WHERE closed = 0;
CREATE TABLE IF NOT EXISTS outbox(
  seq INTEGER PRIMARY KEY AUTOINCREMENT, hazard_id TEXT NOT NULL, message_id TEXT NOT NULL, payload BLOB NOT NULL,
  received_at TEXT NOT NULL, correlation_id TEXT NOT NULL, traceparent TEXT NOT NULL);`

const (
	upsertDetectionSQL = `INSERT INTO detections(key,satellite,minute,lat,lon,confidence,frp,status,group_id)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET confidence=excluded.confidence, frp=excluded.frp,
status=excluded.status, group_id=excluded.group_id`
	upsertGroupSQL = `INSERT INTO fire_groups(id,ref,min_minute,max_minute,size,closed,revision,last_hash,last_payload,
merged_into,fire_status) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET ref=excluded.ref,
min_minute=excluded.min_minute, max_minute=excluded.max_minute, size=excluded.size, closed=excluded.closed,
revision=excluded.revision, last_hash=excluded.last_hash, last_payload=excluded.last_payload,
merged_into=excluded.merged_into, fire_status=excluded.fire_status`
	deleteGroupSQL    = `DELETE FROM fire_groups WHERE id=?`
	insertOutboxSQL   = `INSERT INTO outbox(hazard_id,message_id,payload,received_at,correlation_id,traceparent) VALUES(?,?,?,?,?,?)`
	upsertMetaSQL     = `INSERT INTO meta(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`
	selectMetaSQL     = `SELECT v FROM meta WHERE k=?`
	detectionColumns  = `key,satellite,minute,lat,lon,confidence,frp,status,group_id`
	selectDetection   = `SELECT ` + detectionColumns + ` FROM detections WHERE key=?`
	selectMembersSQL  = `SELECT ` + detectionColumns + ` FROM detections WHERE group_id=? AND status='included'`
	groupColumns      = `id,COALESCE(ref,''),min_minute,max_minute,size,closed,revision,last_hash,last_payload,merged_into,fire_status`
	selectGroupSQL    = `SELECT ` + groupColumns + ` FROM fire_groups WHERE id=?`
	selectOpenGroups  = `SELECT ` + groupColumns + ` FROM fire_groups WHERE closed=0`
	selectOpenMembers = `SELECT d.key,d.satellite,d.minute,d.lat,d.lon,d.confidence,d.frp,d.status,d.group_id
FROM detections d JOIN fire_groups g ON g.id=d.group_id WHERE g.closed=0 AND d.status='included'`
	selectLooseDetections = `SELECT ` + detectionColumns + ` FROM detections WHERE status<>'included' AND minute>=?`
	refTakenSQL           = `SELECT count(*) FROM fire_groups WHERE ref=?`
	selectPendingSQL      = `SELECT seq,hazard_id,message_id,payload,received_at,correlation_id,traceparent FROM outbox ORDER BY seq LIMIT ?`
	deleteSentSQL         = `DELETE FROM outbox WHERE seq<=?`
	countOutboxSQL        = `SELECT count(*) FROM outbox`
	countSinglesSQL       = `SELECT count(*) FROM fire_groups WHERE ref IS NULL AND size=1`
	countLateSQL          = `SELECT count(*) FROM detections WHERE status='late'`
	countFiresSQL         = `SELECT fire_status, count(*) FROM fire_groups WHERE ref IS NOT NULL GROUP BY fire_status`
	selectFirePayloadsSQL = `SELECT last_payload FROM fire_groups WHERE ref IS NOT NULL AND last_payload IS NOT NULL ORDER BY id`
)

// Meta keys.
const (
	metaKafkaOffset = "kafka_offset"
	metaFeedOffset  = "feed_offset"
	metaClock       = "clock"
	metaNextGroup   = "next_group"
)
