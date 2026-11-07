# Catatan laporan P5: perilaku menyimpang Sensor Pantai

> **Asumsi.** Dokumen kontrak dasar Sensor Pantai belum kami terima, karena tautannya tidak ikut dalam PDF spesifikasi. Semua isi catatan ini disimpulkan dari analisis statis image `sustuna/sensor-pantai@sha256:51fbd90d…`, yaitu nama endpoint, tag JSON, pesan galat, dan skenario practice yang tertanam di biner. Image belum dijalankan untuk diamati. Setiap baris berstatus "belum diverifikasi" sampai dokumen kontrak didapat dan perilakunya diamati langsung. Setelah itu, tabel ini serta bagian COASTAL di [kontrak HazardEvent](../api/hazard-event.md#coastal) harus disesuaikan.

Catatan ini menjadi bahan butir 3 "Di laporan" pada Problem 5: perilaku menyimpang yang ditemukan, cara menemukannya, dan cara menanganinya.

## Cara menemukan

1. Lapisan image diunduh dari registry Docker Hub tanpa dijalankan. Isinya satu biner Go statis `/app` dan folder `/data`.
2. String biner dibaca. Simbol Go tidak dihapus, jadi nama paket (`server`, `series`, `scenario`, `state`, `unlock`), tag JSON skenario, nama variabel lingkungan, dan pesan galat terlihat.
3. Biner memuat satu skenario practice dalam bentuk JSON. Nilai-nilainya tidak kami pakai di kode, karena spesifikasi menganggap penanganan yang bergantung pada ID, seed, urutan, atau pola profil latihan tidak menyelesaikan persoalan.

## Antarmuka yang disimpulkan

| Bagian | Isi | Status |
| --- | --- | --- |
| Endpoint | `GET /v1/observations` dengan `cursor` dan `limit` 1..1000, `GET /v1/stations`, `GET /healthz` | Belum diverifikasi |
| Autentikasi | Bearer token dari `PANTAI_AUTH_TOKEN` | Belum diverifikasi |
| Respons observasi | `items`, `next_cursor`, `generated_at` | Belum diverifikasi |
| Field item | `observation_id`, `station_id`, `observed_at`, `sea_level_anomaly_m`, `wave_height_m`, `quality`, `critical` | Belum diverifikasi |
| Galat | `unauthorized`, `rate_limited`, `bad_request`, `unavailable` | Belum diverifikasi |
| Konfigurasi image | `PANTAI_PROFILE` (practice atau exam), `PANTAI_SPEED` 1..100000, `PANTAI_SEED`, `PANTAI_STATE_DIR`, `PANTAI_KEY_FILE`, `PANTAI_ADDR` | Belum diverifikasi |

## Perilaku menyimpang dan penanganannya

| Perilaku | Asal temuan | Penanganan di sensor-adapter | Status |
| --- | --- | --- | --- |
| Sensor tidak melayani selama satu jendela waktu dan menjawab 503 | Field skenario `outage_503`, pesan "sensor sedang tidak melayani" | Dihitung gagal. Breaker terbuka setelah 3 kegagalan dan hanya meloloskan satu probe tiap 5 sampai 60 detik. Status sumber menjadi `DOWN` | Belum diverifikasi |
| Respons lambat | Field skenario `slow` dengan `latency_ms` | Deadline 2 detik per permintaan, lalu dihitung gagal | Belum diverifikasi |
| Respons menggantung | Field skenario `hang` | Deadline 2 detik dan satu permintaan berjalan pada satu waktu, jadi hanya satu koneksi yang tertahan | Belum diverifikasi |
| Body terpotong | Field skenario `truncate` dan writer pemotong di server | Body disisihkan utuh sebagai `truncated_response` dan dihitung gagal. Cursor tidak maju | Belum diverifikasi |
| Observasi dikirim ulang | Field skenario `dup` dengan `delay_sec` | `source_ref_id` adalah `station_id` dan `observed_at`, sehingga ulangan menghasilkan `hazard_id` yang sama. Aggregator menyaringnya lewat content hash dan Notifier lewat baris unik per hazard dan severity | Belum diverifikasi |
| Item melanggar kontrak | Field skenario `invalid` serta nama mutasi `missing_field`, `wrong_type`, `out_of_range`, `unknown_station`, `future_observed_at`, dan `bad_quality` | Validasi umum per item. Pelanggar dikirim sebagai `contract_violation` ke `unprocessed` dan tidak menjadi HazardEvent, termasuk bila ditandai kritis | Belum diverifikasi |
| Kualitas data diragukan | Field skenario `suspect` dan nilai `suspect` | Diterima sebagai data valid dan tetap diteruskan bila kritis. Nilai yang diterima diatur lewat `SENSOR_QUALITIES`, bawaan `ok,suspect`. Nilai `ok` adalah tebakan | Belum diverifikasi |
| Stasiun diam | Field skenario `silent` | Stasiun yang datanya lebih tua dari `SENSOR_STALE_AFTER` dicantumkan di `GET /status` sebagai `stale_stations` | Belum diverifikasi |
| Data datang terlambat | Field skenario `late` | Observasi lama tetap diproses selama tidak melewati `generated_at`. Event kritis yang terlambat tetap dikirim | Belum diverifikasi |
| Sensor mengaku sehat padahal datanya kedaluwarsa | Deskripsi Problem 5, `/healthz` terpisah dari data | Kesehatan ditentukan dari umur data menurut `generated_at`, bukan dari `/healthz`. Status `DEGRADED` dengan `stale_since` dikirim ke Aggregator | Belum diverifikasi |
| Pembatasan laju | Galat `rate_limited` dan token bucket di server | 429 menahan breaker selama `Retry-After`. Laju polling dibatasi paling banyak 5 permintaan per detik | Belum diverifikasi |
| Banjir data | Mode `flood` dan deskripsi "mengirim semuanya sekaligus" | Halaman penuh diambil lagi setelah 200 ms, dengan ukuran halaman 500, sampai antrean habis | Belum diverifikasi |

## Yang perlu dicocokkan saat dokumen kontrak tersedia

- Nilai `quality` yang sah dan arti `suspect`.
- Rentang wajar `sea_level_anomaly_m` dan `wave_height_m`. Bawaannya -20..20 m dan 0..30 m.
- Bentuk `GET /v1/stations` beserta field provinsi dan koordinat.
- Arti `next_cursor` saat tidak ada data baru.
- Pemetaan severity COASTAL. Saat ini event kritis menjadi AWAS dan sisanya mengikuti besar anomali.
