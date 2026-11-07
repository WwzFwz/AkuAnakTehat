# sensor-adapter

[Peta repository](../../README.md) · [Kontrak HazardEvent](../../docs/api/hazard-event.md#coastal) · [Peringatan](../../docs/api/alerts.md) · [Metrik](../../docs/api/metrics.md)

Mengisolasi Sensor Pantai dari bagian BNPB lain. Adapter memanggil sensor lewat circuit breaker, memvalidasi setiap observasi terhadap kontrak dasar, mengirim event kritis langsung ke Notifier, dan mengirim data valid sebagai HazardEvent COASTAL ke Aggregator.

## Kontrak yang dipakai

> **Asumsi.** Dokumen kontrak dasar Sensor Pantai belum kami terima. Bentuk API, aturan validasi, dan nilai bawaan di bawah disimpulkan dari analisis statis image `sustuna/sensor-pantai`, yang belum dijalankan untuk diamati. Semuanya harus dicocokkan ulang bila dokumen itu tersedia. Daftar lengkapnya ada di [catatan P5](../../docs/laporan-m2/catatan-p5-sensor-pantai.md).

- `GET /v1/observations?cursor=<c>&limit=<1..1000>` dengan `Authorization: Bearer <PANTAI_AUTH_TOKEN>` menjawab `{"items":[...],"next_cursor":"...","generated_at":"..."}`.
- Satu item berisi `observation_id`, `station_id`, `observed_at`, `sea_level_anomaly_m`, `wave_height_m`, `quality`, dan `critical`.
- `GET /v1/stations` berisi daftar stasiun beserta provinsi dan koordinatnya.
- Galat yang dikenal adalah `unauthorized`, `rate_limited`, `bad_request`, dan `unavailable`.

## Ketahanan

| Mekanisme | Konfigurasi | Alasan |
| --- | --- | --- |
| Deadline per permintaan | `SENSOR_REQUEST_TIMEOUT=2s` | Sensor yang lambat atau menggantung tidak menahan siklus berikutnya |
| Circuit breaker | Buka setelah `SENSOR_BREAKER_FAILURES=3` kegagalan beruntun. Jeda terbuka mulai `5s`, berlipat dua tiap probe gagal sampai `60s`, dengan jitter ±20%. Saat setengah terbuka hanya satu probe yang lewat | Permintaan ke sensor yang sakit tetap jarang dan tidak melonjak. Breaker menutup sendiri saat probe berhasil, tanpa intervensi |
| `Retry-After` | Galat 429 menahan breaker terbuka selama waktu yang diminta sensor | Berhenti mengetuk saat sensor meminta jeda |
| Bulkhead | Satu permintaan berjalan pada satu waktu, satu koneksi per host, pod sendiri, dan topik sendiri | Kegagalan sensor tidak memakai sumber daya jalur BMKG dan PVMBG |
| Batas laju | Jeda `SENSOR_POLL_INTERVAL=1s`, atau `SENSOR_MIN_GAP=200ms` saat halaman penuh | Paling banyak 5 permintaan per detik walaupun sensor membanjiri data |
| Kesehatan dari kesegaran data | `SENSOR_STALE_AFTER=90s` menurut `generated_at` sensor | Sensor bisa menjawab 200 dengan data kedaluwarsa. Status `DEGRADED` dan `stale_since` dikirim ke Aggregator sebagai `source_status`, dan breaker terbuka berarti `DOWN` |

Client tidak pernah membaca dari sensor. Jawaban Client API berasal dari storage dan menyertakan status sumber, sehingga tetap cepat saat sensor bermasalah. `GET /status` adapter menampilkan status breaker dan kesegaran data dari memori.

## Validasi kontrak

Setiap item diperiksa sendiri, sehingga satu item rusak tidak menjatuhkan item lain dalam halaman yang sama. Semua aturan bersifat umum dan tidak bergantung pada ID, seed, urutan, atau pola profil latihan.

| Alasan | Aturan |
| --- | --- |
| `malformed_item` | Item bukan objek JSON |
| `missing_field` | Field wajib tidak ada atau bernilai null |
| `wrong_type` | Tipe field salah, termasuk angka yang dikirim sebagai teks dan waktu yang bukan RFC 3339 |
| `unknown_station` | `station_id` tidak ada di daftar stasiun |
| `out_of_range` | Anomali muka laut di luar `SENSOR_SEA_LEVEL_MIN_M..MAX_M` (bawaan -20..20 m) atau tinggi gelombang di luar `SENSOR_WAVE_MIN_M..MAX_M` (bawaan 0..30 m) |
| `bad_quality` | `quality` di luar `SENSOR_QUALITIES` (bawaan `ok,suspect`) |
| `future_observed_at` | `observed_at` lebih dari `SENSOR_FUTURE_TOLERANCE=60s` setelah `generated_at` |
| `truncated_response`, `malformed_response` | Body respons terpotong atau tidak berisi `items`. Seluruh body disisihkan dan dihitung sebagai permintaan gagal |

Item yang melanggar dikirim sebagai `contract_violation` dengan byte asli dan alasan, lalu disimpan Aggregator di `unprocessed`. Item itu tidak pernah menjadi HazardEvent, termasuk bila ditandai kritis.

## Jalur kritis

Observasi valid yang ditandai `critical` dikirim lebih dulu ke `bnpb.coastal.critical.v1`, dan adapter menunggu ACK-nya sebelum mengirim data biasa dari halaman yang sama. Cursor baru disimpan setelah semua pesan diakui Kafka. Bila Kafka gagal, halaman dibaca ulang dan deduplikasi di Aggregator serta Notifier menyaring ulangannya. Jalur ini tidak menyentuh PostgreSQL.

## Konfigurasi lain

| Variabel | Bawaan | Arti |
| --- | --- | --- |
| `SENSOR_URL`, `SENSOR_TOKEN` | `http://sensor-pantai:8080`, wajib | Token yang sama dengan `PANTAI_AUTH_TOKEN` sensor |
| `CURSOR_PATH` | `/data/cursor` | Posisi baca. Hilangnya berkas ini hanya membuat adapter membaca ulang dari awal |
| `SENSOR_PAGE_SIZE` | `500` | |
| `SENSOR_STATION_REFRESH`, `SENSOR_STATUS_INTERVAL` | `10m`, `30s` | |
| `HTTP_ADDR` | `:8096` | `/health`, `/ready` (Kafka saja), `/status`, `/metrics` |

Untuk Compose, buat `env/sensor-pantai.env` berisi token acak yang sama untuk sensor dan adapter:

```bash
t=$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n'); printf 'SENSOR_TOKEN=%s\nPANTAI_AUTH_TOKEN=%s\n' "$t" "$t" > env/sensor-pantai.env
```

Di Kubernetes, `scripts/deploy/deploy.sh` membuat Secret `sensor-pantai` sekali saja. Kunci skenario ujian dipasang sebagai Secret `sensor-pantai-exam` dengan kunci `key` saat demo.
