# Uji Compose P4 dan P5, 7 November 2026

Stack Compose lengkap dengan profil `streams` (proyek `bnpb-streams`, satu laptop, VM k3s dimatikan) dijalankan dari branch `m2/streams` terhadap Feed Satelit latihan (`speed` 60) dan image Sensor Pantai profil practice dengan `PANTAI_SPEED=10`. Angka di bawah dibaca dari metrik dan log layanan. Ini bukan uji di cluster k3s dan bukan sesi ujian.

## P4: feed satelit

| Pengamatan | Hasil |
| --- | --- |
| Backlog feed dari offset 0 sampai sekitar 796 ribu kejadian | Konektor menyusul dalam sekitar 5 menit. `bnpb_feed_offset` melewati `latest_offset`, dan `bnpb_fire_processing_lag_records` bernilai 1 |
| Putus dari sisi feed | Feed menutup koneksi (`EOF`) 5 kali. Setiap sambungan ulang mulai tepat di offset berikutnya, dan `bnpb_feed_gaps_total` bernilai 0 |
| Jaringan konektor diputus sekitar 90 detik (`docker network disconnect`) | Status `SATELIT` menjadi `DEGRADED` setelah 90 detik tanpa kejadian, lalu `HEALTHY` lagi 26 detik setelah jaringan kembali, dengan 0 celah. Versi awal butuh sekitar 85 detik karena klien memakai ulang koneksi HTTP/2 yang sudah mati. Ping kesehatan HTTP/2 (`ReadIdleTimeout` 10 s) memperbaikinya. Memaksa HTTP/1.1 tidak bisa dipakai karena feed membalas dengan frame HTTP/2 |
| feed-connector dimatikan paksa (`docker kill`) | Offset terakhir yang di-commit 801370, dan konektor baru mulai dari 801371. Transaksi Kafka dan pembacaan posisi bekerja pada broker sungguhan |
| fire-processor dimatikan paksa | Pulih dari SQLite di offset Kafka 806613 (feed 801370) dengan 582 kelompok terbuka, lalu melanjutkan tanpa deteksi terlambat dan tanpa outbox tertinggal |
| Hasil pembentukan | 12.613 kebakaran `active`, 2 `shrunk`, dan 80.141 deteksi tunggal, dengan 0 deteksi terlambat setelah perbaikan watermark |
| Latensi sampai pesan kanonik masuk Kafka (header `received_at` ke CreateTime) | SATELIT p50 0,14 s, p95 0,21 s, maksimum 1,1 s |
| Latensi sampai tersimpan (`bnpb_ingest_lag_seconds` Aggregator, jendela 90 detik saat tunak) | SATELIT p50 ≤ 5 s, p95 ≤ 30 s. Ekor ini terjadi di ingest Aggregator, bukan di konektor atau pemroses, dan sudah diteruskan ke pemilik Aggregator |

### Temuan: heartbeat tidak boleh memajukan watermark

Versi awal memajukan watermark dengan `virtual_now` heartbeat saat satelit diam. Pada run pertama, 79.882 deteksi (sekitar 28%) tertandai terlambat. Pengukuran ulang atas 320 ribu kejadian pertama menunjukkan keterlambatan terhadap deteksi terbaru hanya p99 202 menit dan paling lama 306 menit. Laporan susulan sebuah lintasan tetap datang setelah jeda diam, dan `virtual_now` berbeda dari waktu deteksi antara -830 dan +491 menit. Watermark kini murni dari waktu deteksi, dan tes `TestStragglerAfterSilentPeriodIsNotLate` mengunci perilaku itu.

## P5: Sensor Pantai

| Pengamatan | Hasil |
| --- | --- |
| Kontrak yang disimpulkan dari image | Data asli sensor lolos validasi tanpa pelanggaran. Profil practice tidak menghasilkan data invalid (`invalid` permille 0), jadi jalur pelanggaran hanya teruji di unit test |
| Event kritis | 3 dari 3 event kritis sensor sampai ke klien SSE dan dikonfirmasi. Latensi `received_at` sampai tanda terima adalah 1,02 s, 0,03 s, dan 0,03 s. Tidak ada yang hilang |
| Gangguan 503 sensor (jendela `outage_503`) | Breaker terbuka setelah 3 kegagalan. Probe tunggal dikirim pada sekitar +5 s, +12 s, dan +24 s, lalu breaker menutup sendiri dan status kembali `HEALTHY` setelah sekitar 41 detik. Sensor hanya menerima 5 permintaan, sedangkan 38 siklus ditolak breaker |
| Antrean peringatan biasa | Backlog kebakaran menghasilkan sekitar 10 ribu peringatan biasa. Notifier kini mengirim peringatan `critical` lebih dulu, sehingga peringatan kritis tidak antre di belakang backlog itu |

### Temuan di luar layanan stream

- `source_status` gagal disimpan di Aggregator dengan galat `inconsistent types deduced for parameter $3 (SQLSTATE 42P08)` pada `sqlSourceStatus`, sehingga status Sensor Pantai di storage tetap `DOWN`. Pemilik Aggregator memperbaikinya di commit 9c85a0a. Setelah digabung ke branch ini dan image di-build ulang, `SENSOR_PANTAI` tersimpan `HEALTHY` beserta `last_attempt_at` dan `last_success_at` di ketiga shard.
- `SATELIT` sempat tetap `DOWN` tanpa waktu di `source_status`, karena feed-connector belum mengirim `source_status`. Kini feed-connector mengirimnya. Saat akses internet konektor diputus, status menjadi `DEGRADED` dengan `stale_since` berisi waktu kejadian terakhir, lalu kembali `HEALTHY` setelah jaringan pulih.
- `env/aggregator.env` dan `env/clients.json` lokal yang dibuat sebelum M2 tidak memuat `SHARD_n_DATABASE_URL` dan scope `alert:read`. Lingkungan lama perlu dibuat ulang atau disesuaikan sebelum menjalankan stack M2.
