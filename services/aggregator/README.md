# aggregator

[Peta repository](../../README.md) · [Kontrak integrasi](../../docs/api/README.md)

Aggregator adalah pemilik tiga shard PostgreSQL BNPB. Satu image menjalankan semua peran berikut, dan setiap instance menjalankan semuanya sekaligus.

| Peran | Isi |
| --- | --- |
| `poll` | Leader per sumber dipilih consumer group `bnpb-poll-leader`. Setiap siklus polling adalah satu transaksi Kafka yang dipagari broker |
| `ingest` | Membaca `bnpb.ingest.raw.v1`, `bnpb.catalog.raw.v1`, dan `bnpb.field-reports.v1` dengan `read_committed`, lalu menyimpan ke shard pemilik |
| `query` | API internal: daftar dan detail lintas shard, Audit API, ops, dan analitik |
| `relay` | Satu relay outbox per shard, dipegang instance yang memiliki advisory lock shard itu |
| `retry` | Mencoba ulang pesan `retrying` yang jadwalnya sudah tiba |

**Port:** 9000 untuk API internal, `/health`, `/ready`, dan `/metrics`.

## Komponen

| Folder | Tanggung jawab |
| --- | --- |
| `internal/domain/hazard` | HazardEvent, content hash, `hazard_id` UUIDv5, serta nilai sumber, jenis bahaya, dan severity |
| `internal/domain/tsunami` | Warning tsunami dan peringkat severity |
| `internal/application/canonicalize` | Pemeriksaan payload, decode per record dengan alasan galat bernama, pemetaan ke HazardEvent, dan adaptasi skema yang dinyatakan |
| `internal/application/ingest` | Penerapan pesan, penahanan per hazard, pencatatan pesan gagal, dan proses ulang |
| `internal/application/query` | Daftar lintas unit dan detail, beserta penanda partial |
| `internal/application/audit` | Audit API sesuai Lampiran A |
| `internal/application/unprocessed` | Daftar, payload, proses ulang, dan retry pesan gagal |
| `internal/application/analytics` | Penjumlahan agregat per unit |
| `internal/adapter/inbound/http` | Rute internal, kredensial per pemanggil, format galat M1 dan Lampiran A, serta metrik dan span per rute |
| `internal/adapter/inbound/kafka` | Pemilihan leader dan pembaca topik ingest |
| `internal/adapter/outbound/postgres` | Shard set, routing hash, transaksi per shard, fan-out baca, lease relay, monitor, dan bootstrap akun |
| `internal/adapter/outbound/kafka` | Publisher polling transaksional, producer outbox, dan producer katalog |
| `internal/adapter/outbound/sourcehttp` | Klien HTTP sumber, posisi dari header `Date`, dan pemotongan body berukuran besar |
| `internal/adapter/outbound/kubernetes` | Lokasi pod shard untuk `/internal/audit/location` |
| `internal/worker/*` | Loop poller, ingest, relay, retrier, dan pemuat katalog |
| `cmd/aggregator`, `cmd/migrate`, `cmd/catalog-loader` | Perakitan service, Job migrasi, dan Job pemuat katalog |

`internal/architecture_test.go` memastikan domain dan application tidak mengimpor adapter, worker, atau pustaka teknologi.

## Menjalankan

Compose menjalankan tiga shard tanpa replica:

```bash
docker compose up -d --build --wait
```

Job `aggregator-migrate` menerapkan migrasi ke ketiga shard sebelum Aggregator mulai. `/ready` hanya gagal saat instance sedang berhenti. Satu shard yang mati tidak membuat instance dianggap tidak sehat. Saat menerima SIGTERM, instance membalas `/ready` dengan 503 selama `SHUTDOWN_DRAIN`, lalu menutup koneksi.

Muat katalog sintetis 30.000 gempa:

```bash
docker compose --profile tools run --rm --build catalog-loader -count 30000 -seed 42
```

Katalog asli dimuat dengan `-file <path> -format json|jsonl|csv` dan, untuk CSV, `-columns event_id=id,magnitude=mag,...`.

## Konfigurasi

| Variabel | Bawaan | Arti |
| --- | --- | --- |
| `SHARD_COUNT`, `SHARD_<n>_DATABASE_URL`, `SHARD_<n>_REPLICA_URL` | 3 | Primary wajib, replica opsional |
| `KAFKA_BROKERS` | `kafka:9092` | Daftar broker |
| `INTERNAL_KEY`, `ANALYTICS_KEY`, `AUDIT_TOKEN` | wajib | Kredensial per pemanggil |
| `BMKG_URL`, `BMKG_API_KEY`, `PVMBG_URL`, `PVMBG_TOKEN` | wajib | Sumber yang dipoll |
| `POLL_OVERLAP` | 120s | Jendela tumpang tindih polling, cukup untuk jam mock yang bergeser 45 detik |
| `LEADER_SESSION_TIMEOUT` | 10s | Batas sebuah leader dianggap hilang |
| `POLL_RESET_BACKOFF` | 15s | Jeda sebelum membangun ulang producer transaksional yang rusak. Harus lebih besar dari session timeout |
| `INGEST_RETRY_BUDGET` | 10s | Lama mencoba ulang satu pesan sebelum dialihkan ke `unprocessed` |
| `UNIT_READ_TIMEOUT`, `REQUEST_TIMEOUT` | 1s, 1500ms | Batas baca per shard dan per permintaan |
| `SCHEMA_ADAPTATIONS` | kosong | Adaptasi skema yang sudah ditinjau, lihat [ops](../../docs/api/ops.md) |
| `AGGREGATOR_ROLES` | semua | Peran yang dijalankan instance ini |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | kosong | Endpoint OTLP HTTP. Bila kosong, trace tidak dikirim |

Daftar lengkap ada di `internal/config/config.go`. Nilai yang tidak valid menghentikan proses saat mulai.
