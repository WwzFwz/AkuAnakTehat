# fire-processor

[Peta repository](../../README.md) · [Kontrak HazardEvent](../../docs/api/hazard-event.md#wildfire) · [Metrik](../../docs/api/metrics.md)

Membentuk kebakaran dari deteksi VIIRS di `bnpb.satellite.raw.v1` sesuai Definisi Kebakaran, lalu mengirim HazardEvent WILDFIRE kanonik ke `bnpb.ingest.raw.v1`. State hanya disimpan di SQLite milik layanan ini.

## Cara kerja

- **Deteksi.** Kunci deteksi dibentuk dari token JSON feed apa adanya. Deteksi yang sudah pernah diterima diabaikan, dan deteksi dengan confidence `l` disimpan tetapi tidak dihitung.
- **Keterhubungan.** Deteksi masuk indeks kisi 0,01 derajat. Dua deteksi terhubung bila jarak haversine dengan radius bumi 6371,0088 km paling jauh 1,0 km dan selisih waktunya paling lama 360 menit. Kelompok yang tersambung digabung bertahap.
- **Waktu.** Waktu deteksi adalah `acq_date` dan `acq_time` dalam UTC. Watermark adalah median waktu deteksi terbaru tiap satelit dikurangi batas terlambat, dan tidak pernah mundur. Median mengabaikan satu satelit yang jamnya terlalu cepat dan satu yang sedang diam. Heartbeat sengaja tidak memajukan watermark. Pada feed latihan, laporan susulan dari satu lintasan tetap datang setelah satelit diam, dan `virtual_now` berbeda berjam-jam dari waktu deteksi. Versi awal yang memajukan watermark dengan heartbeat menandai sekitar 28% deteksi sebagai terlambat, padahal keterlambatan terbesar terhadap deteksi terbaru hanya 306 menit.
- **Keterlambatan.** Batas terlambat adalah `FIRE_ALLOWED_LATENESS`, bawaan 6 jam. Pada 320 ribu kejadian pertama aliran latihan, keterlambatan terhadap deteksi terbaru adalah p99 202 menit dan paling lama 306 menit. Deteksi yang tiba dalam batas itu tetap memperbarui kebakarannya. Deteksi yang melewati batas disimpan dengan status `late`, dihitung di `bnpb_fire_late_detections_total`, dan tidak mengubah kebakaran yang sudah selesai.
- **Selesai dikenali.** Kelompok ditutup saat watermark melewati deteksi terbarunya ditambah 360 menit, karena deteksi yang tidak terlambat sudah pasti terlalu jauh untuk terhubung. Kelompok yang ditutup dikeluarkan dari memori. Koreksi yang datang belakangan tetap diterapkan dengan memuatnya lagi dari SQLite.
- **Pembaruan dan penarikan.** `update` mengubah FRP atau confidence, sedangkan `retract` menarik deteksi. Kelompok dihitung ulang, dan HazardEvent yang sama diperbarui. Bila kelompok terpecah, bagian tertua yang masih berupa kebakaran mempertahankan identitas, dan bagian lain menjadi kebakaran baru. Kebakaran yang tersisa satu deteksi menjadi `shrunk`, yang habis menjadi `retracted`, dan yang terserap kebakaran lain menjadi `merged`.
- **Identitas.** `source_ref_id` adalah hash detection_keys pembentuk kebakaran, lihat [kontrak HazardEvent](../../docs/api/hazard-event.md#wildfire). `hazard_id` memakai rumus UUIDv5 yang sama dengan Aggregator.

## Jaminan pemrosesan

Satu batch record mentah, perubahan state, baris outbox, offset Kafka, dan watermark ditulis dalam satu transaksi SQLite. Bila proses mati di tengah batch, ia melanjutkan dari offset batch terakhir yang tersimpan dengan state yang sama persis. Pemrosesan mengikuti urutan offset dan tidak memakai jam dinding, jadi hasil akhirnya sama dengan pemrosesan tanpa gangguan. Hal ini diuji oleh `internal/processor/recovery_test.go` dengan SQLite sungguhan.

Relay outbox mengirim baris berurutan dan menghapusnya setelah ACK Kafka. Crash di antara keduanya mengirim ulang pesan dengan `message_id` yang sama, dan Aggregator mengenali isi yang tidak berubah lewat content hash. Hasilnya adalah efek tepat sekali di storage dengan pengiriman at-least-once.

Bila disk node hilang, pod mulai dengan SQLite kosong dan membaca ulang topik mentah dari awal retensi 7 hari. Identitas yang dihasilkan sama karena urutan dan isinya sama.

## Selisih dengan referensi asisten (P4.6)

`scripts/fire_compare.py` membandingkan kebakaran kami dari Audit API dengan berkas referensi berdasarkan detection_keys, sehingga identitas yang berbeda tidak dianggap selisih. Penyebab selisih yang kami perkirakan sebelum referensi diterima adalah sebagai berikut.

| Penyebab | Arah selisih |
| --- | --- |
| Kebakaran `shrunk`, `retracted`, dan `merged` tetap ada sebagai HazardEvent karena M1 tidak punya jalur hapus | Kami punya lebih banyak event. Skrip hanya menghitung yang `active` |
| Deteksi yang melewati batas terlambat 6 jam tidak mengubah kebakaran | Referensi yang dihitung tanpa batas waktu bisa punya anggota lebih banyak atau kebakaran tambahan |
| Rumus jarak dan radius bumi di ambang 1,0 km | Pasangan deteksi tepat di batas bisa terhubung di satu sisi saja |
| Titik pusat memakai rata-rata aritmetika koordinat | Bila referensi memakai bobot FRP, koordinat dan `area_name` dekat batas provinsi bisa berbeda |
| Tabel provinsi buatan sendiri | `area_name` berbeda tidak memengaruhi pencocokan, hanya isi field |

Sebelum referensi asisten tersedia, `scripts/fire_reference.py` membangun referensi batch independen dari berkas SSE yang disimpan, dan `cmd/fire-replay` memutar berkas yang sama lewat engine layanan tanpa Kafka. Pada feed latihan lengkap (827.320 kejadian), 13.000 dari 13.000 kebakaran cocok persis. Lihat [bukti P4.6](../../docs/evidence/m2-streams-2026-11-07/p4-reference.md).

```bash
go run ./cmd/fire-replay -in feed.sse -out fires.json
python scripts/fire_reference.py feed.sse reference.json
python scripts/fire_compare.py --ours fires.json --reference reference.json
```

Jalankan skrip dengan token audit di variabel lingkungan:

```bash
AUDIT_TOKEN=<token> python services/fire-processor/scripts/fire_compare.py --audit-url http://192.168.56.11:30080 --reference referensi.json --out docs/evidence/p4/compare.md
```

## Konfigurasi

| Variabel | Bawaan | Arti |
| --- | --- | --- |
| `SQLITE_PATH` | `/data/fire.db` | Di Kubernetes berada di hostPath agar pod bisa pindah node |
| `KAFKA_BROKERS` | `kafka:9092` | |
| `KAFKA_SOURCE_TOPIC`, `KAFKA_INGEST_TOPIC` | `bnpb.satellite.raw.v1`, `bnpb.ingest.raw.v1` | |
| `FIRE_ALLOWED_LATENESS` | `6h` | Batas terlambat dalam waktu feed |
| `FIRE_BATCH_SIZE` | `1000` | Record per transaksi SQLite |
| `FIRE_STATS_INTERVAL` | `15s` | Jeda pembaruan gauge dari SQLite |
| `HTTP_ADDR` | `:8095` | `/health`, `/ready`, `/metrics`, dan `/stats` berisi jumlah deteksi tunggal, deteksi terlambat, outbox, dan kebakaran per status |
