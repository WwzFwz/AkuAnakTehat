# Peringatan Tim Lapangan

[Indeks kontrak](README.md)

Notifier mengirim peringatan ke CLI Tim Lapangan lewat Server-Sent Events, lalu CLI membalas dengan tanda terima. Peringatan dikirim ulang sampai tanda terimanya ada, jadi tanda terima adalah bukti bahwa peringatan sampai. Kontrak ini dipakai Notifier dan `tools/field-cli`. Perubahan setelah kontrak dibekukan harus disetujui Dzaky.

## Dua jalur masuk

| Jalur | Sumber | Isi | Bergantung pada PostgreSQL |
| --- | --- | --- | --- |
| `critical` | `bnpb.coastal.critical.v1`, group `bnpb-notifier-critical` | HazardEvent COASTAL yang ditandai kritis oleh Sensor Pantai, dikirim sensor-adapter | Tidak |
| `regular` | `bnpb.hazard-events.v1`, group `notifier` | Event SIAGA dan AWAS dari relay outbox Aggregator | Ya |

Jalur kritis tidak menunggu outbox, sehingga tetap berjalan saat shard sedang failover. Event COASTAL yang sama nanti juga datang lewat jalur `regular` setelah tersimpan. Notifier menyimpan satu baris per pasangan `hazard_id` dan `severity`, jadi event itu tidak dikirim dua kali. Kenaikan severity, misalnya dari SIAGA menjadi AWAS, tetap menjadi peringatan baru.

Posisi baca `bnpb.coastal.critical.v1` disimpan di SQLite setelah baris peringatan tersimpan, lalu offset group di-commit. Bila Notifier mati di antaranya, record dibaca ulang dan baris unik menyaring ulangannya, sehingga tidak ada event kritis yang hilang. Saat partisi diberikan, Notifier mulai dari posisi di SQLite. Bila file SQLite hilang, kedua topik dibaca ulang dari awal, seperti dijelaskan di [kontrak consumer](consumers.md). Pesan yang bukan HazardEvent COASTAL dari `SENSOR_PANTAI`, atau yang kuncinya berbeda dari `hazard_id`, masuk DLQ `bnpb.hazard-events.v1.dlq`.

## Autentikasi

Semua rute di bawah memakai `Authorization: Bearer <access_token>` dari Auth Service. Notifier memverifikasi JWT secara lokal dengan kunci publik yang sama dengan Client API, toleransi jam `JWT_LEEWAY=60s`, `iss=bnpb-auth`, dan `aud=bnpb-api`. Token wajib memiliki scope `alert:read`, dan saat ini scope itu hanya dimiliki klien `field-team`.

Setiap perangkat wajib mengirim ID perangkat lewat header `X-Device-ID` atau query `device_id`, berisi 1 sampai 64 karakter `[A-Za-z0-9._-]`. Tanda terima dicatat per perangkat.

Bila Notifier berjalan tanpa kunci publik, rute peringatan menjawab 503 `alerts_disabled` dan tidak pernah melayani peringatan tanpa autentikasi.

| Kode | `error.code` | Arti |
| --- | --- | --- |
| 400 | `bad_request` | `device_id` atau `alert_id` tidak valid |
| 401 | `unauthorized` | Token tidak ada, rusak, atau kedaluwarsa. CLI meminta token baru lalu menyambung ulang |
| 403 | `forbidden` | Token tidak memiliki scope `alert:read` |
| 404 | `not_found` | `alert_id` tidak dikenal |
| 503 | `unavailable` atau `alerts_disabled` | SQLite tidak dapat dipakai atau kunci JWT tidak ada |

Body galat berbentuk `{"error":{"code":"unauthorized","message":"token tidak valid"}}`.

## GET /v1/alerts/stream

Membuka aliran `text/event-stream`. Rute ini diteruskan Traefik dari titik masuk publik ke Notifier.

1. Saat tersambung, Notifier mengirim semua peringatan yang `received_at`-nya masih dalam `ALERT_WINDOW` (bawaan 6 jam) dan belum punya tanda terima dari perangkat ini. Jendela dihitung dari `received_at`, bukan dari waktu baris dibuat, sehingga event lama yang dibaca ulang setelah SQLite dibangun ulang tidak dikirim lagi. Peringatan `critical` dikirim lebih dulu, lalu sisanya urut menurut `alert_id`, jadi antrean peringatan biasa tidak pernah menunda peringatan kritis.
2. Peringatan `critical` yang baru dikirim begitu tersimpan. Peringatan `regular` yang baru menunggu putaran berikutnya.
3. Setiap `ALERT_RESEND_INTERVAL` (bawaan 3 detik), peringatan yang belum punya tanda terima dari perangkat ini dikirim lagi. Semua peringatan `critical` ikut, sedangkan peringatan `regular` paling banyak `ALERT_REGULAR_BATCH` (bawaan 20) per putaran. Batas ini menjaga agar ribuan peringatan biasa, misalnya setelah backlog feed, tidak memenuhi koneksi di depan peringatan kritis.
4. Setiap 15 detik dikirim komentar `: ping` agar koneksi yang mati cepat terdeteksi.

```text
id: 17
event: alert
data: {"alert_id":17,"hazard_id":"37e12ab2-9343-5719-af7d-6e21e8043fcb","severity":"AWAS","path":"critical","received_at":"2026-11-14T00:00:01.120Z","created_at":"2026-11-14T00:00:01.180Z","hazard":{...}}
```

`hazard` berisi HazardEvent seperti diterima Notifier, yaitu pesan kanonik sensor-adapter untuk jalur `critical` dan objek `hazard` dari envelope untuk jalur `regular`. `received_at` adalah waktu data pertama kali diterima BNPB, yaitu header `received_at` dari sensor-adapter pada jalur kritis dan `ingested_at` pada jalur biasa.

Header `Last-Event-ID` diterima tetapi tidak menentukan apa yang dikirim. Yang menentukan adalah tanda terima, jadi peringatan yang pernah terkirim tetapi belum dikonfirmasi tetap dikirim ulang setelah CLI menyambung kembali. CLI wajib menyaring peringatan berdasarkan `alert_id` agar tidak menampilkannya dua kali.

## POST /v1/alerts/{alert_id}/receipt

Mencatat bahwa perangkat menerima satu peringatan. Body tidak diperlukan. Pengiriman ulang tanda terima yang sama aman dan tidak dihitung dua kali.

```json
{"alert_id":17,"device_id":"cli-posko-1","first_receipt":true}
```

`first_receipt` bernilai `true` hanya untuk tanda terima pertama peringatan itu dari perangkat mana pun. Saat itulah latensi pengiriman diukur, dari `received_at` sampai tanda terima, ke `bnpb_alert_delivery_seconds{path}`.

## GET /alerts (internal)

Rute ini hanya bisa dicapai dari dalam cluster atau lewat `kubectl port-forward`, karena Traefik hanya meneruskan `/v1/alerts`. Skrip rekonsiliasi memakainya untuk membandingkan event kritis sensor dengan tanda terima.

| Parameter | Arti |
| --- | --- |
| `after` | `alert_id` terakhir dari halaman sebelumnya, bawaan 0 |
| `limit` | 1 sampai 1000, bawaan 100 |

```json
{"items":[{"alert_id":17,"hazard_id":"...","severity":"AWAS","path":"critical","received_at":"...","created_at":"...","hazard":{},"first_receipt_at":"2026-11-14T00:00:02.010Z","receipts":1}],"next_after":null}
```

## Target keandalan

SLO jalur peringatan adalah 99% peringatan kritis menerima tanda terima pertama dalam 5 detik sejak `received_at`, dan 0 peringatan kritis tanpa tanda terima di akhir game day. Error budget-nya 1% peringatan yang terlambat. Pemakaiannya dihitung dari `bnpb_alert_delivery_seconds{path="critical"}` dan `bnpb_alerts_pending_receipt`.

## Konfigurasi Notifier

| Variabel | Bawaan | Arti |
| --- | --- | --- |
| `KAFKA_CRITICAL_TOPIC` | `bnpb.coastal.critical.v1` | Topik jalur kritis |
| `KAFKA_CRITICAL_GROUP_ID` | `bnpb-notifier-critical` | Consumer group jalur kritis |
| `JWT_PUBLIC_KEY_FILE` | kosong | Kunci publik Ed25519. Kosong berarti rute peringatan menjawab 503 |
| `JWT_ISSUER`, `JWT_AUDIENCE`, `JWT_LEEWAY` | `bnpb-auth`, `bnpb-api`, `60s` | Sama dengan Client API |
| `ALERT_WINDOW` | `6h` | Umur peringatan, dihitung dari `received_at`, yang masih dikirim ke perangkat |
| `ALERT_RESEND_INTERVAL` | `3s` | Jeda kirim ulang peringatan tanpa tanda terima |
| `ALERT_HEARTBEAT_INTERVAL` | `15s` | Jeda komentar `: ping` |
| `ALERT_REGULAR_BATCH` | `20` | Peringatan `regular` paling banyak per putaran kirim ulang |
