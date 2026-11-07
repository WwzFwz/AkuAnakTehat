# Metrik, trace, dan log

[Indeks kontrak](README.md)

Kontrak ini dipakai semua layanan agar dashboard Grafana, aturan alert, dan pencarian trace bisa dibuat sebelum layanannya selesai.

## Metrik

Setiap layanan membuka `GET /metrics` dalam format Prometheus pada port HTTP-nya sendiri, tanpa autentikasi. NetworkPolicy hanya mengizinkan Prometheus memanggil rute itu, dan Traefik tidak meneruskannya. Prometheus menemukan target lewat anotasi pod `prometheus.io/scrape: "true"`, `prometheus.io/port`, dan `prometheus.io/path`.

Nama metrik berawalan `bnpb_`. Durasi dalam detik dan ukuran dalam byte. Label berikut **tidak boleh** dipakai karena nilainya tidak terbatas: `hazard_id`, `source_ref_id`, `correlation_id`, `message_id`, `report_id`, `client_id`, `device_id`, dan path HTTP mentah.

Bucket histogram durasi adalah `0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60`.

### Semua layanan

| Metrik | Jenis | Label |
| --- | --- | --- |
| `bnpb_http_requests_total` | counter | `service`, `route`, `method`, `code` |
| `bnpb_http_request_duration_seconds` | histogram | `service`, `route`, `method` |
| `bnpb_outbound_requests_total` | counter | `service`, `dependency`, `operation`, `outcome` |
| `bnpb_outbound_request_duration_seconds` | histogram | `service`, `dependency`, `operation` |
| `bnpb_kafka_records_produced_total` | counter | `service`, `topic`, `outcome` |
| `bnpb_kafka_records_consumed_total` | counter | `service`, `topic`, `outcome` |

`route` berisi pola rute seperti `/v1/hazards/{id}`. `outcome` bernilai `ok` atau `error`. `dependency` bernilai `postgres`, `kafka`, `redis`, `bmkg`, `pvmbg`, `feed`, `sensor`, `aggregator`, `auth`, atau `kubernetes`.

### Aggregator

| Metrik | Jenis | Label | Arti |
| --- | --- | --- | --- |
| `bnpb_poll_leader` | gauge | `source` | 1 bila instance ini leader sumber itu |
| `bnpb_poll_cycles_total` | counter | `source`, `outcome` | `outcome` bernilai `ok`, `failed`, `skipped`, atau `fenced` |
| `bnpb_poll_fenced_total` | counter | `source` | Transaksi ditolak broker karena ada leader yang lebih baru |
| `bnpb_ingest_records_total` | counter | `kind`, `source`, `outcome` | `outcome` bernilai `stored`, `unchanged`, `stale`, `unprocessed`, atau `held` |
| `bnpb_ingest_lag_seconds` | histogram | `kind`, `source` | Waktu dari header `received_at` sampai HazardEvent tersimpan |
| `bnpb_shard_up` | gauge | `unit`, `role` | 1 bila salinan menjawab pemeriksaan terakhir |
| `bnpb_shard_healthy_copies` | gauge | `shard` | Jumlah salinan sehat per shard |
| `bnpb_shard_hazard_rows` | gauge | `shard`, `source` | Jumlah HazardEvent per shard, diperbarui tiap 30 detik oleh pemegang relay shard itu |
| `bnpb_shard_writes_total` | counter | `shard` | Baris HazardEvent yang ditulis per shard |
| `bnpb_query_partial_total` | counter | `route` | Jawaban yang ditandai partial |
| `bnpb_outbox_pending` | gauge | `shard` | Baris outbox yang belum terkirim |
| `bnpb_outbox_relay_owner` | gauge | `shard` | 1 bila instance ini pemegang relay shard itu |
| `bnpb_unprocessed_messages` | gauge | `source`, `status` | Jumlah pesan `retrying` dan `parked` |
| `bnpb_field_reports_total` | counter | `outcome` | `stored`, `duplicate`, `conflict`, atau `invalid` |

Nama `shard` bernilai `shard-1` sampai `shard-3`, dan `unit` mengikuti [Audit API](audit.md#unit-penyimpanan).

### Layanan lain

| Pemilik | Metrik | Jenis | Label |
| --- | --- | --- | --- |
| Client API | `bnpb_admission_rejected_total` | counter | `class`, `reason` |
| Client API | `bnpb_admission_in_flight` | gauge | `class` |
| feed-connector | `bnpb_feed_offset` | gauge | tanpa label |
| feed-connector | `bnpb_feed_latest_offset` | gauge | tanpa label |
| feed-connector | `bnpb_feed_reconnects_total` | counter | `reason` |
| feed-connector | `bnpb_feed_gaps_total` | counter | tanpa label |
| fire-processor | `bnpb_fire_watermark_lag_seconds` | gauge | tanpa label |
| fire-processor | `bnpb_fire_late_detections_total` | counter | tanpa label |
| fire-processor | `bnpb_fire_single_detections` | gauge | tanpa label |
| fire-processor | `bnpb_fire_open_groups` | gauge | tanpa label |
| fire-processor | `bnpb_fire_processing_lag_records` | gauge | tanpa label |
| sensor-adapter | `bnpb_sensor_breaker_state` | gauge | tanpa label, 0 tertutup, 1 setengah terbuka, 2 terbuka |
| sensor-adapter | `bnpb_sensor_requests_total` | counter | `outcome` |
| sensor-adapter | `bnpb_sensor_violations_total` | counter | `reason` |
| sensor-adapter | `bnpb_sensor_data_age_seconds` | gauge | tanpa label |
| Notifier | `bnpb_alert_delivery_seconds` | histogram | `path`, dari `received_at` sampai tanda terima |
| Notifier | `bnpb_alerts_delivered_total` | counter | `path` |
| Notifier | `bnpb_alerts_pending_receipt` | gauge | tanpa label |

`path` bernilai `critical` atau `regular`. `class` bernilai `field-team`, `bnpb-ops`, atau `media`. Pemilik layanan boleh menambah metrik dengan pola yang sama, dan mengusulkannya ke Dzaky agar tercatat di sini.

## Trace

- Semua layanan Go memakai OpenTelemetry dan mengirim span lewat OTLP HTTP ke `http://jaeger-collector:4318`.
- Variabel yang dibaca adalah `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME`, `OTEL_TRACES_SAMPLER`, dan `OTEL_TRACES_SAMPLER_ARG`. Bawaannya `parentbased_traceidratio` dengan rasio 1.0. Selama load test rasionya diturunkan ke 0.01 lewat ConfigMap.
- Bila collector mati, span dibuang tanpa menghambat permintaan.
- Konteks dibawa dengan header W3C `traceparent` pada HTTP dan pada header pesan Kafka. Pembaca Kafka membuat span anak dari header itu.

| Nama span | Dibuat oleh |
| --- | --- |
| `HTTP <METHOD> <route>` | Server HTTP |
| `GET <dependency>` | Klien HTTP keluar |
| `kafka.produce <topic>` | Penulis Kafka |
| `kafka.consume <topic>` | Pembaca Kafka, satu span per pesan |
| `postgres <operasi> <unit>` | Aggregator per shard, misalnya `postgres list shard-2` |
| `poll <endpoint>` | Leader polling, satu span per endpoint per siklus |

Atribut span yang dipakai adalah `bnpb.correlation_id`, `bnpb.source`, `bnpb.unit`, `bnpb.kind`, dan `bnpb.hazard_id`. Atribut boleh memuat ID karena tidak menjadi label metrik.

## Log

Satu baris JSON per kejadian ke stdout, dengan field `time`, `level`, `msg`, `service`, dan `correlation_id` seperti M1. Log yang berada di dalam span juga memuat `trace_id`. Kredensial, token, dan payload data tidak pernah ditulis ke log.

Panggilan keluar ditulis sebagai `outbound_call` dengan `latency_ms`. Panggilan ke sumber dan API Kubernetes selalu ditulis. Panggilan ke PostgreSQL dan Kafka hanya ditulis bila gagal atau memakan waktu sedikitnya 100 ms, karena dengan tiga shard satu siklus polling sudah memicu puluhan statement. Latensi setiap panggilan tetap tercatat di `bnpb_outbound_request_duration_seconds`.
