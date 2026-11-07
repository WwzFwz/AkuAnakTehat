# feed-connector

[Peta repository](../../README.md) · [Kontrak topik](../../docs/api/topics.md#bnpbsatelliterawv1) · [Metrik](../../docs/api/metrics.md)

Membaca aliran SSE Feed Satelit dan menulis setiap kejadian sebagai satu pesan ke `bnpb.satellite.raw.v1`. Konektor tidak mengubah isi kejadian, sehingga fire-processor bisa memproses ulang aliran yang sama kapan saja.

## Cara kerja

1. Saat mulai dan setiap menyambung ulang, konektor membaca `feed_offset` terbesar dari record yang sudah di-commit di Kafka. Offset berikutnya dipakai sebagai titik lanjut, dikirim lewat `Last-Event-ID`, atau `?from=0` untuk topik kosong.
2. Kejadian dikumpulkan per batch, paling banyak `FEED_BATCH_SIZE` atau tiap `FEED_FLUSH_INTERVAL`, lalu ditulis dalam satu transaksi Kafka.
3. Setiap offset harus tepat satu lebih besar dari sebelumnya. Offset yang berulang dibuang, sedangkan offset yang melompat menutup koneksi dan konektor meminta lagi dari offset yang hilang.
4. Koneksi tanpa kejadian selama `FEED_IDLE_TIMEOUT` dianggap mati dan ditutup.
5. Setiap kegagalan menunggu dengan backoff eksponensial dan jitter. Galat `too_many_connections` menunggu minimal 5 detik, dan `unauthorized` langsung menunggu `FEED_BACKOFF_MAX`.

Jaminannya adalah setiap offset feed tersimpan tepat sekali di topik. Feed mengirim at-least-once saat menyambung ulang, pemeriksaan offset menyaring ulangan, dan transaksi menyatukan isi batch dengan posisi baca.

Konektor juga melaporkan kesehatan feed ke Aggregator sebagai `source_status` lewat `bnpb.ingest.raw.v1`, dengan producer terpisah dari transaksi feed. Statusnya `HEALTHY` selama kejadian (termasuk heartbeat) tersimpan, `DEGRADED` setelah `FEED_STALE_AFTER` tanpa kejadian, dan `DOWN` setelah `FEED_DOWN_AFTER` atau langsung saat token ditolak. Status dikirim saat berubah dan diulang tiap `FEED_STATUS_INTERVAL`, dengan `stale_since` berisi waktu kejadian terakhir.

Konektor berjalan satu instance dengan strategi `Recreate`, karena feed menolak koneksi kedua. `transactional.id` yang tetap juga memagari instance lama bila dua pod sempat hidup bersamaan.

## Berkas

| Paket | Tanggung jawab |
| --- | --- |
| `internal/relay` | Sesi, pemeriksaan offset, batch, backoff, dan alasan menyambung ulang. Tidak mengenal HTTP maupun Kafka |
| `internal/sse` | Parser Server-Sent Events |
| `internal/pump` | Satu goroutine pembaca body SSE |
| `internal/feed` | Klien HTTP Feed Satelit dan pemetaan galat Lampiran A |
| `internal/kafka` | Producer transaksional dan pembacaan posisi terakhir |

## Konfigurasi

| Variabel | Bawaan | Alasan |
| --- | --- | --- |
| `SATELLITE_BASE_URL`, `SATELLITE_TOKEN` | wajib | Dari Secret `satellite-feed` atau `env/satellite.env`. Token tidak pernah ditulis ke log |
| `KAFKA_BROKERS`, `KAFKA_TOPIC` | `kafka:9092`, `bnpb.satellite.raw.v1` | |
| `KAFKA_TRANSACTIONAL_ID` | `bnpb-feed-connector` | Tetap per tugas agar penulis baru memagari penulis lama |
| `FEED_START_OFFSET` | `0` | Hanya dipakai bila topik masih kosong |
| `FEED_BATCH_SIZE` | `500` | Pada percepatan 60 kali feed mengirim ribuan kejadian per detik, jadi batch menjaga jumlah transaksi tetap kecil |
| `FEED_FLUSH_INTERVAL` | `200ms` | Batas tunda saat feed lambat |
| `FEED_IDLE_TIMEOUT` | `90s` | Heartbeat feed tiba kira-kira tiap 17 detik pada percepatan 60 kali |
| `FEED_BACKOFF_MIN`, `FEED_BACKOFF_MAX` | `1s`, `30s` | |
| `KAFKA_INGEST_TOPIC` | `bnpb.ingest.raw.v1` | Tujuan `source_status` |
| `FEED_STATUS_INTERVAL`, `FEED_STALE_AFTER`, `FEED_DOWN_AFTER` | `30s`, `90s`, `5m` | Ambang `DEGRADED` sama dengan idle timeout, karena heartbeat tiba jauh lebih sering dari itu |
| `HTTP_ADDR` | `:8094` | `/health`, `/ready` (memeriksa Kafka saja), `/metrics` |

## Verifikasi

Jalankan `go test ./...`, `go vet ./...`, dan `go test -race ./...` dari folder ini.
