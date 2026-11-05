# AkuAnakTehat

Platform koordinasi kebencanaan BNPB untuk **IF4031 Arsitektur Aplikasi Terdistribusi, Milestone 2**. Sistem menggabungkan data gempa, tsunami, gunung api, hotspot satelit, dan Sensor Pantai, lalu menyajikannya sesuai hak akses pengguna di atas Kubernetes dengan banyak node.

> **Status: sedang dikerjakan.** README ini mengikuti rancangan M2 dan akan berubah mengikuti implementasi. Bagian bertanda *belum tersedia* belum bisa dijalankan. Untuk menjalankan versi M1 yang sudah selesai, gunakan [README_old.md](README_old.md).

M2 melanjutkan sistem M1 dengan satu perubahan besar pada jalur tulis, yaitu semua data masuk lewat Kafka lebih dulu sebelum disimpan ke tiga shard PostgreSQL. BMKG dan PVMBG tetap berupa mock sintetis, sedangkan Feed Satelit dan Sensor Pantai disediakan asisten.

## Arsitektur

![Arsitektur sistem BNPB M2](docs/laporan-m2/assets/figures/01-arsitektur.svg)

Garis penuh berarti data berjalan searah panah, dan dua kepala panah berarti data berjalan dua arah. Garis putus-putus berarti permintaan ke pihak yang dipanggil, dan jawabannya kembali lewat jalur yang sama.

Setiap service berjalan sebagai pod terpisah dan mengakses penyimpanan miliknya sendiri. Kepemilikan penyimpanan ditegakkan NetworkPolicy, jadi komponen lain secara teknis tidak bisa terhubung ke storage milik service lain.

Sistem memisahkan empat alur agar kegagalan di satu sisi tidak langsung menghambat sisi lain.

1. **Pengambilan data.** Semua instance Aggregator bergabung ke satu Kafka consumer group, dan hanya leader tiap sumber yang melakukan polling. Hasil polling dan posisinya ditulis dalam satu transaksi Kafka, sehingga leader lama yang bangun kembali ditolak broker. `feed-connector` membaca Feed Satelit lewat SSE, `sensor-adapter` mengisolasi Sensor Pantai, dan `catalog-loader` memuat katalog gempa.
2. **Penyimpanan.** Pekerja ingest membaca topik mentah dengan `read_committed`, lalu memilih shard dari hash `source` dan `source_ref_id`. Pesan yang gagal disimpan utuh di tabel `unprocessed` dengan status `retrying` atau `parked`.
3. **Pembacaan data.** Client memperoleh JWT dari Auth Service, lalu mengakses Client API lewat Traefik. Aggregator membaca semua shard dan menggabungkan hasilnya. Shard yang tidak terjangkau dilaporkan lewat `partial` dan `unavailable_units`.
4. **Distribusi dan peringatan.** Relay mengirim outbox per shard ke `bnpb.hazard-events.v1`. Event kritis Sensor Pantai melewati `bnpb.coastal.critical.v1` langsung ke Notifier, lalu dikirim lewat SSE ke CLI Tim Lapangan dengan tanda terima, sehingga tetap jalan saat shard sedang failover.

### Tanggung jawab service

| Service | Tanggung jawab | Penyimpanan | Label `role` |
| --- | --- | --- | --- |
| [BMKG Mock](services/bmkg-mock/README.md) | Gempa, warning tsunami, seed, generator, dan API key | Memori lokal | `mock` |
| [PVMBG Mock](services/pvmbg-mock/README.md) | Vulkanik, perubahan skema, pesan rusak, delay, dan outage | Memori lokal | `mock` |
| [Aggregator](services/aggregator/README.md) | Leader, polling, ingest, query lintas shard, relay, dan Audit API | Pemilik 3 shard PostgreSQL | `aggregator` |
| [Client API](services/client-api/README.md) | JWT, scope, proyeksi, kelas prioritas, dan `POST /field-reports` | Tidak persisten | `api` |
| [Auth Service](services/auth-service/README.md) | Access token dan rotasi refresh token | Pemilik Redis | `api` |
| `feed-connector` *(belum tersedia)* | Membaca Feed Satelit dan menulis deteksi ke Kafka | Posisi di Kafka | `other` |
| `fire-processor` *(belum tersedia)* | Membentuk kebakaran dari deteksi hotspot | SQLite sendiri | `broker` |
| `sensor-adapter` *(belum tersedia)* | Validasi Sensor Pantai dan circuit breaker | Tidak persisten | `other` |
| Sensor Pantai | Image dari asisten | Milik image | `sensor` |
| `analytics-dashboard` *(belum tersedia)* | Halaman agregasi per jenis bahaya | Tidak persisten | `other` |
| [Dashboard Updater](services/dashboard-updater/README.md) | View hazard versi terbaru | SQLite sendiri | `consumer` |
| [Notifier](services/notifier/README.md) | Jalur kritis, SSE, tanda terima, dan deduplikasi | SQLite sendiri | `consumer` |
| [Pemda Portal](services/pemda-portal/README.md) | Subscriber tambahan tanpa perubahan producer | SQLite sendiri | `consumer` |

Semua PostgreSQL dan Redis berlabel `role=store`, sedangkan Kafka berlabel `role=broker`. Traefik, observabilitas, dan semua Job berlabel `role=other`. Detail endpoint dan format event tersedia pada [kontrak API](docs/api/README.md).

## Teknologi dan alasan pemilihan

| Teknologi | Penggunaan dan alasan |
| --- | --- |
| Go 1.24.2 | Tetap dari M1. Module terpisah menjaga build setiap service. |
| k3s | Kubernetes ringan yang wajib pada M2. |
| PostgreSQL 16.8 dan Patroni | 3 shard dengan primary dan replica. Patroni dipilih karena nama labelnya bisa diatur, sehingga `role=store` tetap utuh. |
| Apache Kafka 3.9.1 dan franz-go | 3 broker dengan replication factor 3. Transaksi Kafka sekaligus menjadi fencing leader. |
| Redis 7.4.2 | Sesi refresh token, satu instance di Node A. |
| Traefik | Titik masuk yang dipasang sendiri di namespace aplikasi. |
| SQLite melalui modernc | State `fire-processor` dan view tiap consumer. |
| Prometheus, Grafana, Jaeger | Metrik, alert, dan jejak permintaan. |
| Kustomize | Manifest kode sendiri dengan overlay `dev` dan `demo`. |
| k6 0.57.0 | Load test native dari mesin di luar cluster. |

Alasan dan alternatif tiap pilihan tercatat di laporan M2. Sistem belum memakai TLS internal, dan Redis, Auth Service, serta Notifier berjumlah 1 instance di Node A sebagai batasan versi satu laptop.

## Struktur repository

```text
AkuAnakTehat/
|-- services/
|   |-- aggregator/          # Leader, ingest, query, shard, outbox, Audit API
|   |-- auth-service/        # JWT, refresh token, Redis
|   |-- client-api/          # API publik, scope, kelas prioritas, laporan lapangan
|   |-- bmkg-mock/           # Gempa dan warning tsunami sintetis
|   |-- pvmbg-mock/          # Vulkanik, mode skema, delay, outage
|   |-- feed-connector/      # Belum tersedia: SSE ke Kafka
|   |-- fire-processor/      # Belum tersedia: pembentukan kebakaran
|   |-- sensor-adapter/      # Belum tersedia: isolasi Sensor Pantai
|   |-- analytics-dashboard/ # Belum tersedia: dashboard analitik
|   |-- dashboard-updater/   # View event di SQLite
|   |-- notifier/            # Jalur kritis dan deduplikasi
|   `-- pemda-portal/        # Subscriber tambahan
|-- tools/field-cli/         # Client Tim Lapangan
|-- deploy/                  # Belum tersedia: manifest Kubernetes
|-- scripts/
|   |-- secrets/             # Bootstrap kredensial lokal
|   |-- cluster/             # Belum tersedia: pemasangan k3s dan tambah node
|   |-- deploy/              # Belum tersedia: deploy satu perintah
|   |-- check/               # Uji unit, integrasi, dan regresi
|   |-- demo/                # Helper demo
|   |-- loadtest/            # Skenario k6
|   |-- gameday/             # Belum tersedia: latihan dan rekonsiliasi
|   `-- trace/               # Penelusuran correlation ID
|-- docs/
|   |-- api/                 # Kontrak HTTP, storage, port, event
|   |-- runbook/             # Belum tersedia: playbook per alert
|   |-- evidence/            # Hasil pengujian
|   |-- laporan/             # Laporan M1
|   `-- laporan-m2/          # Laporan dan diagram M2
|-- infra/                   # Konfigurasi infrastruktur
|-- env/                     # Konfigurasi lokal; secret diabaikan Git
|-- .github/workflows/       # Uji CI dan secret scanning
|-- docker-compose.yml       # Stack pengembangan dan CI
`-- go.work                  # Workspace module Go
```

## Menjalankan sistem

*Belum tersedia.* Bagian ini akan berisi langkah dari kondisi awal. Rencananya seperti berikut, dan perintah di bawah belum bisa dijalankan.

```sh
sh scripts/cluster/install-k3s.sh
sh scripts/deploy/deploy.sh
kubectl get pods -n sistem-informasi-kebencanaan-bnpb
```

Tester Agent dipasang dengan manifest resmi tanpa diubah, setelah namespace aplikasi dibuat.

```sh
kubectl apply -f https://raw.githubusercontent.com/susTuna/if4031-tester-agent/ebb55261711123a9a211739ffbf140a275caa6da/manifest.yaml
```

### Deklarasi topologi

Tabel ini masih rencana dan diperbarui setelah keputusan perangkat demo.

| Node | Peran | Jenis | Host fisik | CPU dan RAM host |
| --- | --- | --- | --- | --- |
| `node-a` | Control plane dan worker | VM VirtualBox | ASUS ROG Flow X16 | Ryzen 9 6900HS, 8 core 16 thread, 15,3 GiB |
| `node-b` | Worker | VM VirtualBox | ASUS ROG Flow X16 | Ryzen 9 6900HS, 8 core 16 thread, 15,3 GiB |
| `node-c` | Worker | VM VirtualBox | ASUS ROG Flow X16 | Ryzen 9 6900HS, 8 core 16 thread, 15,3 GiB |

Load test dijalankan dari ASUS TUF A14 dengan Ryzen 7 8845HS, 8 core 16 thread, dan RAM 16 GB. Mesin ini bukan node cluster.

### Variabel konfigurasi

*Belum tersedia.* Tabel lengkap ditulis setelah manifest stabil. Daftar variabel M1 ada di [README_old.md](README_old.md), dan contoh nilainya ada di [.env.example](.env.example). Kredensial disimpan sebagai Secret, sedangkan konfigurasi lain sebagai ConfigMap.

### Konfigurasi load test

*Belum tersedia.* Bagian ini akan memuat skenario 10.000 VU, perubahan instance 3 ke 5 ke 2, dan perbandingan throughput 1 dan 3 instance.

## Demo dan pengujian

*Belum tersedia.* Tabel berikut menjadi daftar skenario yang harus bisa dipicu. Kolom perintah diisi saat skripnya selesai.

| Skenario | Perintah | Perilaku yang diperiksa |
| --- | --- | --- |
| P1, penyimpanan terbagi | Belum tersedia | Data tersebar, node hilang tanpa HazardEvent hilang, node baru ikut menanggung data, dan dashboard menandai angka belum lengkap. |
| P2, banyak instance | Belum tersedia | Satu leader per sumber, jam bergeser dan freeze tanpa dua penulis, 10.000 VU, dan ganti versi tanpa gagal. |
| P3, pesan gagal dan laporan | Belum tersedia | Skema tidak kompatibel disimpan, pesan rusak tidak merusak sistem, proses ulang tanpa duplikat, dan laporan berbalas 202 tidak hilang. |
| P4, feed satelit | Belum tersedia | Kebakaran sesuai definisi, keterlambatan, retract, percepatan 60 kali, dan pemulihan pemroses. |
| P5, Sensor Pantai | Belum tersedia | Nol event kritis hilang, circuit breaker, Tim Lapangan tetap dilayani, dan pemulihan tanpa intervensi. |

Skenario latihan Tester Agent dijalankan seperti berikut.

```sh
kubectl exec -n tester-agent daemonset/tester-agent -- /app list
kubectl exec -n tester-agent daemonset/tester-agent -- /app run practice <nama>
```

### Pemulihan setelah pengujian

*Belum tersedia.* Skrip pengembalian kondisi awal akan berada di `scripts/gameday/`.

## Kontribusi kelompok

| Anggota | Perancangan dan validasi | Implementasi |
| --- | --- | --- |
| **Dzaky Aurelia Fawwaz (13523065)** | Merancang arsitektur dan mekanisme penyelesaian P1 hingga P5 | Platform Kubernetes, shard, leader, ingest, Audit API, pesan gagal, feed satelit, Sensor Pantai, dan Notifier. |
| **Muhammad Alfansya (13523005)** | Membantu verifikasi dan validasi kesesuaian rancangan dengan spesifikasi | PVMBG Mock, observabilitas, Client API, CLI Tim Lapangan, dashboard analitik, serta load test dan game day. |

Tabel ini mengikuti pembagian tugas M2 dan diperbarui di akhir pengerjaan.
