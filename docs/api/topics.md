# Topik Kafka M2

[Indeks kontrak](README.md)

Semua data masuk BNPB lewat Kafka lebih dulu, lalu pekerja ingest Aggregator menyimpannya ke shard PostgreSQL. Dokumen ini menetapkan nama topik, kunci, partisi, header, dan bentuk pesan. Perubahan setelah kontrak dibekukan harus disetujui Dzaky.

## Cluster

| Pengaturan | Nilai demo | Nilai Compose dan CI |
| --- | --- | --- |
| Broker | 3 broker KRaft dengan peran broker dan controller | 1 broker |
| Alamat | `kafka-0.kafka:9092,kafka-1.kafka:9092,kafka-2.kafka:9092` | `kafka:9092` |
| `default.replication.factor` | 3 | 1 |
| `min.insync.replicas` | 2 | 1 |
| `offsets.topic.replication.factor` | 3 | 1 |
| `transaction.state.log.replication.factor` | 3 | 1 |
| `transaction.state.log.min.isr` | 2 | 1 |
| `message.max.bytes` dan `replica.fetch.max.bytes` | 16777216 | 16777216 |
| `auto.create.topics.enable` | false | false |

Topik dibuat oleh `infra/kafka/init-topics.sh`, yang dipakai Compose dan Job Kubernetes. Replication factor dan min ISR berasal dari variabel `KAFKA_REPLICATION_FACTOR`, `KAFKA_MIN_ISR`, `KAFKA_CATALOG_REPLICATION_FACTOR`, dan `KAFKA_CATALOG_MIN_ISR`.

## Daftar topik

| Topik | Penulis | Pembaca | Kunci | Partisi | RF demo | Retensi |
| --- | --- | --- | --- | --- | --- | --- |
| `bnpb.poll.control.v1` | Leader polling Aggregator | Consumer group pemilihan leader | `claim:<SOURCE>` | 2 | 3 | compact |
| `bnpb.ingest.raw.v1` | Leader polling, fire-processor, sensor-adapter, feed-connector (`source_status` saja) | Pekerja ingest Aggregator | Lihat tabel jenis pesan | 6 | 3 | 24 jam |
| `bnpb.catalog.raw.v1` | Job catalog-loader | Pekerja ingest Aggregator | `hazard_id` | 6 | 2 | 24 jam |
| `bnpb.field-reports.v1` | Client API | Pekerja ingest Aggregator | `report_id` | 3 | 3 | 7 hari |
| `bnpb.satellite.raw.v1` | feed-connector | fire-processor | tanpa kunci | 1 | 3 | 7 hari |
| `bnpb.coastal.critical.v1` | sensor-adapter | Notifier | `hazard_id` | 3 | 3 | 7 hari |
| `bnpb.hazard-events.v1` | Relay outbox Aggregator | Dashboard Updater, Notifier, Pemda Portal | `hazard_id` | 6 | 3 | 7 hari |
| `bnpb.hazard-events.v1.dlq` | Ketiga consumer | Operator | kunci asal | 3 | 3 | 7 hari |

Semua topik memakai `max.message.bytes=16777216` dan `cleanup.policy=delete`, kecuali `bnpb.poll.control.v1` yang memakai `compact`.

`bnpb.catalog.raw.v1` sengaja memakai replication factor 2 dan min ISR 1. Dengan 3 broker dan 6 partisi, tiap broker hanya memegang sekitar dua pertiga katalog, sehingga P1.1 tetap terpenuhi sejak katalog dikirim, tanpa menunggu retensi menghapusnya. Bila satu broker hilang di tengah pemuatan, Job catalog-loader dijalankan ulang, dan kunci unik di storage mencegah data ganda.

Jumlah partisi tidak boleh diubah setelah topik dibuat, karena pemetaan kunci ke partisi ikut berubah dan urutan per kunci rusak.

## Aturan baca dan tulis

- Semua pembaca memakai `isolation.level=read_committed`, termasuk tiga consumer M1. Tanpa itu, pesan dari leader lama yang transaksinya dibatalkan tetap terbaca.
- Semua penulis memakai `acks=all` dan idempotent producer.
- Penulis transaksional memakai `transactional.id` yang tetap per tugas, bukan per instance, supaya penulis baru memagari penulis lama.

| Penulis transaksional | `transactional.id` |
| --- | --- |
| Leader polling BMKG | `bnpb-poller-BMKG` |
| Leader polling PVMBG | `bnpb-poller-PVMBG` |
| feed-connector | `bnpb-feed-connector` |

## Consumer group

| Group | Pemilik | Topik |
| --- | --- | --- |
| `bnpb-poll-leader` | Aggregator | `bnpb.poll.control.v1`, hanya untuk memilih leader |
| `bnpb-aggregator-ingest` | Aggregator | `bnpb.ingest.raw.v1`, `bnpb.catalog.raw.v1`, `bnpb.field-reports.v1` |
| `dashboard-updater`, `notifier`, `pemda-portal` | Consumer M1 | `bnpb.hazard-events.v1` |
| `bnpb-notifier-critical` | Notifier | `bnpb.coastal.critical.v1` |

fire-processor menyimpan offset `bnpb.satellite.raw.v1` di SQLite miliknya, jadi ia membaca partisi secara langsung dan tidak memakai consumer group.

## Header

Semua pesan di topik ingest, katalog, laporan lapangan, satelit, dan pesisir membawa header berikut. Nilai header berupa teks UTF-8.

| Header | Wajib | Isi |
| --- | --- | --- |
| `message_id` | Ya | ID unik pesan, maksimal 128 karakter `[A-Za-z0-9._:-]`. Pesan yang dikirim ulang tetap memakai ID yang sama |
| `kind` | Ya | Jenis pesan pada tabel di bawah |
| `source` | Ya | `BMKG`, `PVMBG`, `SATELIT`, `SENSOR_PANTAI`, atau `FIELD_REPORT` |
| `received_at` | Ya | Waktu data pertama kali diterima BNPB, RFC 3339 UTC dengan pecahan detik. Dipakai untuk mengukur latensi P4 dan P5 |
| `correlation_id` | Ya | Correlation ID alur, mengikuti aturan M1 |
| `traceparent` | Tidak | Konteks trace W3C. Lihat [metrik dan trace](metrics.md) |
| `endpoint` | Untuk `poll_response` dan `poll_status` | `bmkg.seismic-events`, `bmkg.tsunami-warnings`, atau `pvmbg.volcanic-reports` |
| `poll_position` | Untuk `poll_response` | Posisi polling berikutnya, RFC 3339 UTC |
| `content_type` | Tidak | Bawaan `application/json` |
| `payload_size` | Bila terpotong | Ukuran payload asli dalam byte |
| `payload_sha256` | Bila terpotong | SHA-256 payload asli, 64 karakter heksadesimal huruf kecil |
| `violation_reason` | Untuk `contract_violation` | Alasan pelanggaran kontrak, maksimal 1024 karakter |

Value pesan adalah byte payload apa adanya. Pembungkus JSON tidak dipakai, supaya UTF-8 rusak dan JSON terpotong tetap tersimpan utuh sampai ke tabel `unprocessed`.

## Jenis pesan

| `kind` | Topik | Kunci | Value |
| --- | --- | --- | --- |
| `poll_response` | ingest | `<SOURCE>` | Body respons HTTP sumber apa adanya |
| `poll_status` | ingest | `<SOURCE>` | JSON hasil percobaan polling yang gagal |
| `source_status` | ingest | `<SOURCE>` | JSON status sumber dari adapter yang tidak dipoll Aggregator |
| `canonical_hazard` | ingest | `hazard_id` | JSON HazardEvent kanonik, lihat [hazard-event.md](hazard-event.md#pesan-hazardevent-kanonik) |
| `contract_violation` | ingest | `<SOURCE>` | Byte data asli yang melanggar kontrak |
| `catalog_record` | katalog | `hazard_id` | JSON satu gempa dengan field BMKG M1 |
| `field_report` | laporan lapangan | `report_id` | JSON laporan, lihat [field-reports.md](field-reports.md) |

Pesan dengan `kind` yang tidak dikenal disimpan di `unprocessed` dengan status `parked` dan alasan `unknown_kind`.

### poll_response

Satu pesan berisi satu respons HTTP 200 dari satu endpoint. Body tidak dipecah oleh leader, karena pemilahan per record dilakukan pekerja ingest. Body di atas 15 MiB dikirim sebagai 1 MiB pertama, ditambah header `payload_size` dan `payload_sha256`. Pekerja ingest lalu mencatatnya sebagai `oversized`.

### poll_status

```json
{"endpoint":"pvmbg.volcanic-reports","ok":false,"code":"source_timeout","attempted_at":"2026-11-14T00:00:05.123Z"}
```

Hanya percobaan yang gagal yang dikirim. Percobaan yang berhasil tercatat saat pekerja ingest menyimpan `poll_response`. Siklus yang dilewati karena circuit breaker terbuka tidak dihitung sebagai percobaan.

### source_status

```json
{"source":"SENSOR_PANTAI","status":"DOWN","observed_at":"2026-11-14T00:00:05Z","stale_since":"2026-11-13T23:58:00Z","reason":"data_stale"}
```

`status` bernilai `HEALTHY`, `DEGRADED`, atau `DOWN`. `stale_since` wajib ada bila status bukan `HEALTHY`. feed-connector mengirim status `SATELIT` dengan kunci `SATELIT`, dan sensor-adapter mengirim status `SENSOR_PANTAI` dengan kunci `SENSOR_PANTAI`. Keduanya mengirim saat status berubah dan mengulangnya tiap 30 detik.

### catalog_record

```json
{"event_id":"CAT-1998-000123","magnitude":5.4,"depth_km":33,"epicenter_lat":-8.12,"epicenter_lon":110.31,"region_name":"Selatan Jawa","occurred_at":"1998-04-02T11:20:00Z","potential_tsunami":false}
```

Record katalog disimpan sebagai HazardEvent `source=BMKG` dan `hazard_type=SEISMIC`. Record ini tidak masuk outbox, sehingga tidak memicu notifikasi dan tidak mengisi view consumer.

## Topik kontrol polling

Partisi 0 milik BMKG dan partisi 1 milik PVMBG. Pemetaan ini ditetapkan oleh penulis, bukan oleh hash kunci, karena hanya ada dua kunci. Semua instance Aggregator bergabung ke group `bnpb-poll-leader` pada topik ini, dan pemegang partisi menjadi leader sumbernya.

Setiap siklus polling adalah satu transaksi Kafka dengan urutan berikut.

1. Leader menulis record `claim:<SOURCE>` dengan value `{"source":"BMKG","instance":"aggregator-7d9f-x2","claimed_at":"..."}`, lalu menunggu ACK broker.
2. Bila broker menolak karena producer sudah dipagari, leader berhenti tanpa memanggil sumber.
3. Leader memanggil sumber, lalu menulis `poll_response` dan `poll_status` ke `bnpb.ingest.raw.v1` dalam transaksi yang sama.
4. Transaksi di-commit. Leader lama yang bangun setelah freeze ditolak broker pada langkah 1 atau 4, sehingga hasilnya tidak pernah terbaca oleh pembaca `read_committed`.

`poll_position` berasal dari header `Date` respons sumber. Bila header itu hilang atau tidak bisa dibaca, waktu lokal saat permintaan dimulai yang dipakai. Pekerja ingest menyimpan posisi itu ke tabel `poll_positions` di semua shard yang terjangkau setelah seluruh record respons selesai diproses. Leader baru membaca posisi terbesar dari shard yang terjangkau, lalu mengurangi `POLL_OVERLAP` sebelum memanggil sumber. Posisi tidak pernah mendahului data yang sudah tersimpan, jadi pergantian leader paling buruk mengambil ulang data yang sudah ada, dan kunci unik menyaringnya.

## Topik satelit dan pesisir

Isi `bnpb.satellite.raw.v1` dan `bnpb.coastal.critical.v1` diatur pemilik feed-connector, fire-processor, sensor-adapter, dan Notifier. Header pada bagian ini tetap wajib, supaya latensi dan trace bisa diukur lintas layanan. feed-connector menulis satu kejadian SSE sebagai satu pesan, dengan offset feed di header `feed_offset` dan data SSE apa adanya sebagai value.

### bnpb.satellite.raw.v1

| Header | Isi |
| --- | --- |
| `message_id` | `feed:<offset>` |
| `kind` | Nama kejadian SSE, yaitu `detection`, `update`, `retract`, atau `heartbeat` |
| `source` | `SATELIT` |
| `received_at` | Waktu konektor menerima kejadian itu |
| `correlation_id` | `feed-<offset>` |
| `feed_offset` | Offset feed, sama dengan `id` SSE |

Setiap batch adalah satu transaksi Kafka dengan `transactional.id` `bnpb-feed-connector`. Posisi konektor tidak disimpan di tempat lain: saat mulai dan setiap menyambung ulang, konektor membaca `feed_offset` terbesar dari record yang sudah di-commit, lalu meminta feed mulai dari offset berikutnya dengan `Last-Event-ID`. Batch yang gagal di tengah dibatalkan dan dibaca ulang, sehingga tidak ada celah maupun ganda. Heartbeat ikut ditulis karena fire-processor memakainya untuk memajukan watermark saat satelit diam.

### bnpb.coastal.critical.v1

Value adalah HazardEvent COASTAL kanonik yang sama dengan pesan `canonical_hazard` sensor-adapter ke `bnpb.ingest.raw.v1`. Kuncinya `hazard_id`, `message_id` bernilai `critical:<hazard_id>`, dan `kind` bernilai `critical_alert`. sensor-adapter menunggu ACK topik ini sebelum mengirim data biasa dari halaman yang sama, jadi peringatan tidak pernah antre di belakang data biasa. Pembacanya adalah Notifier dengan group `bnpb-notifier-critical`, lihat [peringatan Tim Lapangan](alerts.md).
