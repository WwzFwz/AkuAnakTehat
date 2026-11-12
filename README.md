# AkuAnakTehat

Platform koordinasi kebencanaan BNPB untuk **IF4031 Arsitektur Aplikasi Terdistribusi, Milestone 2**. Sistem menggabungkan data gempa, tsunami, gunung api, hotspot satelit, dan Sensor Pantai, lalu menyajikannya sesuai hak akses pengguna di atas Kubernetes dengan banyak node.

> **Status: sedang dikerjakan.** Platform, Aggregator, dan cluster k3s sudah bisa dijalankan dengan langkah di bawah. Bagian bertanda *belum tersedia* masih dikerjakan. Panduan versi M1 tetap tersedia di [README_old.md](README_old.md).

M2 melanjutkan sistem M1 dengan satu perubahan besar pada jalur tulis, yaitu semua data masuk lewat Kafka lebih dulu sebelum disimpan ke tiga shard PostgreSQL. BMKG dan PVMBG tetap berupa mock sintetis, sedangkan Feed Satelit dan Sensor Pantai disediakan asisten.

Bonus yang dikerjakan adalah node pada host fisik berbeda (node-b dan node-c di laptop kedua) dan kapasitas yang menyesuaikan diri (autoscaler Client API). Cara membuktikan keduanya ada di bagian [Bonus](#bonus).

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
| `feed-connector` | Membaca Feed Satelit dan menulis deteksi ke Kafka | Posisi di Kafka | `other` |
| `fire-processor` | Membentuk kebakaran dari deteksi hotspot | SQLite sendiri | `broker` |
| `sensor-adapter` | Validasi Sensor Pantai, circuit breaker, dan jalur event kritis | Cursor di hostPath | `other` |
| Sensor Pantai | Image dari asisten | Milik image | `sensor` |
| [analytics-dashboard](services/analytics-dashboard/) | Halaman agregasi per jenis bahaya | Tidak persisten | `other` |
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
|   |-- feed-connector/      # SSE Feed Satelit ke Kafka
|   |-- fire-processor/      # Pembentukan kebakaran dengan watermark
|   |-- sensor-adapter/      # Isolasi Sensor Pantai dan jalur kritis
|   |-- analytics-dashboard/ # Dashboard analitik per jenis bahaya
|   |-- dashboard-updater/   # View event di SQLite
|   |-- notifier/            # Jalur kritis dan deduplikasi
|   `-- pemda-portal/        # Subscriber tambahan
|-- tools/field-cli/         # Client Tim Lapangan
|-- deploy/                  # Manifest Kubernetes, overlay dev dan demo
|-- scripts/
|   |-- secrets/             # Bootstrap kredensial lokal
|   |-- cluster/             # VM VirtualBox, pemasangan k3s, dan penggantian node
|   |-- deploy/              # Build image, deploy satu perintah, dan pemuatan katalog
|   |-- check/               # Uji unit, integrasi, dan regresi
|   |-- demo/                # Helper demo
|   |-- loadtest/            # Skenario k6
|   |-- gameday/             # Belum tersedia: latihan dan rekonsiliasi
|   `-- trace/               # Penelusuran correlation ID
|-- docs/
|   |-- api/                 # Kontrak HTTP, storage, port, event
|   |-- runbook/             # Playbook per alert dan template post-mortem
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

Sistem bisa dijalankan dengan dua cara. Compose dipakai untuk pengembangan di satu mesin dan di CI. Cluster k3s di atas VM dipakai untuk demo dan untuk semua pembuktian M2. Semua perintah dijalankan dari direktori utama repository dengan `sh` (Git Bash di Windows), kecuali yang ditandai PowerShell.

### Prasyarat

| Kebutuhan | Dipakai untuk |
| --- | --- |
| Go 1.24.2, Docker Desktop, dan Docker Compose | Membangun image dan menjalankan stack pengembangan |
| VirtualBox 7.2 dan ISO Ubuntu Server 24.04.5 | Node cluster demo |
| `kubectl` dan Python 3 dengan PyYAML | Deploy dan pemeriksaan manifest |
| OpenSSH client | Masuk ke node |

### Pengembangan dengan Compose

```sh
sh scripts/secrets/generate.sh
docker compose config --quiet
docker compose up -d --build --wait --wait-timeout 240
docker compose ps
```

Bootstrap membuat kredensial lokal di `env/`, yang diabaikan Git, dan mempertahankan secret yang sudah ada. Di Windows, gunakan `powershell -NoProfile -File scripts/secrets/generate.ps1`. Compose menjalankan tiga shard PostgreSQL dan satu broker Kafka di satu mesin, jadi tidak dipakai untuk membuktikan kehilangan node. Katalog sintetis dimuat dengan `docker compose --profile tools run --rm --build catalog-loader -count 30000 -seed 42`.

Layanan P4 dan P5 berjalan di profil `streams`. Profil ini butuh `env/satellite.env` berisi `SATELLITE_BASE_URL` dan `SATELLITE_TOKEN` dari asisten, serta `env/sensor-pantai.env` berisi token Sensor Pantai yang sama di dua variabel. Kedua berkas diabaikan Git.

```sh
t=$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n'); printf 'SENSOR_TOKEN=%s\nPANTAI_AUTH_TOKEN=%s\n' "$t" "$t" > env/sensor-pantai.env
docker compose --profile streams up -d --build
```

### Cluster demo dari kondisi awal

Langkah lengkap beserta penggantian node ada di [scripts/cluster/README.md](scripts/cluster/README.md). Ringkasnya seperti berikut.

1. Buat kredensial dan bangun image. Simpan semua image dalam satu arsip, karena node tidak menarik image layanan dari registry.

   ```sh
   sh scripts/secrets/generate.sh
   sh scripts/deploy/build-images.sh save bnpb-images.tar
   ```

2. Sambungkan kedua laptop ke satu jaringan, misalnya hotspot HP, lalu buat VM di host masing-masing (PowerShell). Laptop pertama membuat node-a, sedangkan laptop kedua membuat node-b dan node-c. `-PublicKey` memasang kunci SSH host di VM. `-Bridge` menjembatani VM ke jaringan itu, dan `-Addresses` memberi tiap node alamat tetap di luar rentang DHCP hotspot. Cara memilih alamatnya ada di [panduan cluster](scripts/cluster/README.md#node-di-dua-laptop).

   ```powershell
   powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso <ubuntu-24.04.5-live-server-amd64.iso> -Only a -PublicKey <kunci.pub> -Bridge Wi-Fi -Addresses a=<alamat-a>
   ```

   Tanpa `-Bridge`, VM memakai jaringan host-only `192.168.56.11` sampai `.13`, yang hanya cukup bila semua node berada di satu laptop. Contoh alamat di langkah berikutnya memakai jaringan host-only ini.

3. Salin `scripts/cluster` ke node-a, pasang control plane, lalu gabungkan node lain dengan token yang dicetak.

   ```sh
   sudo sh install-k3s.sh 192.168.56.11
   sudo sh join-node.sh 192.168.56.11 <token> 192.168.56.12 b
   ```

4. Salin `/etc/rancher/k3s/k3s.yaml` dari node-a ke host, ganti `127.0.0.1` dengan alamat node-a, lalu pakai sebagai `KUBECONFIG`. Pastikan semua node `Ready` dengan `kubectl get nodes -L bnpb.io/node`.

5. Impor arsip image di setiap node.

   ```sh
   scp bnpb-images.tar bnpb@<alamat-node>:
   ssh bnpb@<alamat-node> sudo k3s ctr images import bnpb-images.tar
   ```

6. Deploy seluruh sistem dengan satu perintah. Skrip membuat Secret dari `env/`, memeriksa manifest terhadap Lampiran B, menunggu Kafka, shard, dan migrasi, lalu memasang Tester Agent dengan manifest resminya tanpa diubah.

   ```sh
   sh scripts/deploy/deploy.sh demo
   kubectl -n sistem-informasi-kebencanaan-bnpb get pods -o wide
   ```

7. Muat katalog gempa historis dari asisten. Tanpa argumen file, skrip membuat katalog sintetis.

   ```sh
   sh scripts/deploy/load-catalog.sh <katalog.csv> -format csv -columns event_id=<kolom>,magnitude=<kolom>
   ```

Titik masuk publik adalah `http://<alamat-node-mana-pun>:30080`. Dashboard analitik dibuka di port 30400, Grafana di port 30300, dan Jaeger di port 30686 pada node mana pun. Grafana bisa dibaca tanpa login, sedangkan password admin-nya dibuat acak oleh `deploy.sh` di Secret `grafana-admin`. Ketika token Audit dari asisten sudah dibagikan, jalankan ulang deploy dengan `AUDIT_TOKEN=<token> sh scripts/deploy/deploy.sh demo`.

### Deklarasi topologi

| Node | Peran | Jenis | Host fisik | vCPU dan RAM node | CPU dan RAM host |
| --- | --- | --- | --- | --- | --- |
| `node-a` | Control plane dan worker | VM VirtualBox 7.2.2, Ubuntu 24.04.5, k3s v1.31.6 | ASUS ROG Flow X16 GV601RM | 4 vCPU, 5 GiB | AMD Ryzen 9 6900HS, 8 core 16 thread, RAM 16 GB (15,3 GiB terbaca) |
| `node-b` | Worker | VM VirtualBox 7.2.2, Ubuntu 24.04.5, k3s v1.31.6 | ASUS TUF A14 | 3 vCPU, 3,5 GiB | AMD Ryzen 7 8845HS, 8 core 16 thread, RAM 16 GB |
| `node-c` | Worker | VM VirtualBox 7.2.2, Ubuntu 24.04.5, k3s v1.31.6 | ASUS TUF A14 | 3 vCPU, 3,5 GiB | Sama dengan node-b |

Setiap node adalah VM dengan kernel sendiri. Di laptop pertama, VirtualBox berjalan di atas Hyper-V, karena Windows menyalakan hypervisor untuk Virtualization-based Security. node-b dan node-c ditempatkan di laptop kedua karena laptop pertama kehabisan memori bila menampung dua VM. Pada percobaan dua VM di laptop pertama, node-b sempat berhenti 140 detik ([bukti](docs/evidence/m2-2026-11-07/README.md)). Alamat jaringan bersama kedua laptop ditulis di sini setelah ditetapkan.

Kelompok hanya punya dua perangkat fisik, jadi k6 berjalan native di laptop pertama di samping node-a, di luar pod aplikasi mana pun. Laptop pertama dipilih karena hanya menampung satu VM, sehingga masih ada ruang untuk 3,3 sampai 4,1 GB memori k6. k6 dan node-a berbagi CPU laptop yang sama, sehingga angka throughput mutlak bisa lebih rendah daripada kapasitas sebenarnya. Perbandingan 1 dan 3 instance tetap sebanding karena keduanya diukur dalam kondisi yang sama.

### Variabel konfigurasi

Kredensial disimpan sebagai Secret dan konfigurasi lain sebagai ConfigMap atau nilai `env` di manifest. `deploy.sh` membuat Secret dari berkas `env/` hasil bootstrap, sehingga tidak ada kredensial di repository. Untuk Compose, contoh nilai ada di [.env.example](.env.example). Arti dan nilai bawaan tiap variabel ada di README layanan yang ditautkan.

| Komponen | Sumber | Variabel |
| --- | --- | --- |
| [Aggregator](services/aggregator/README.md#konfigurasi) | ConfigMap `aggregator-config` | `HTTP_ADDR`, `SHARD_COUNT`, `KAFKA_BROKERS`, `BMKG_URL`, `PVMBG_URL`, `POLL_OVERLAP`, `LEADER_SESSION_TIMEOUT`, `POLL_RESET_BACKOFF`, `DB_TIMEOUT`, `DB_CONNECT_TIMEOUT`, `DB_POOL_SIZE`, `UNIT_READ_TIMEOUT`, `REQUEST_TIMEOUT`, `SHUTDOWN_DRAIN`, `SCHEMA_ADAPTATIONS`, `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME`, `OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG` |
| Aggregator | Secret `aggregator` | `BMKG_API_KEY`, `PVMBG_TOKEN`, `INTERNAL_KEY`, `ANALYTICS_KEY`, `AUDIT_TOKEN`, `SHARD_<n>_DATABASE_URL`, `SHARD_<n>_REPLICA_URL` |
| Job migrasi Aggregator | Secret `aggregator-migrate` | `APP_DB_USER`, `APP_DB_NAME`, `APP_DB_PASSWORD`, `SHARD_<n>_DATABASE_URL`, `SHARD_<n>_SUPERUSER_URL` |
| [Client API](services/client-api/README.md) | Manifest dan Secret `aggregator` | `HTTP_ADDR`, `JWT_PUBLIC_KEY_FILE`, `JWT_ISSUER`, `JWT_AUDIENCE`, `JWT_LEEWAY`, `AGGREGATOR_URL`, `AGGREGATOR_TIMEOUT`, `KAFKA_BROKERS`, `INTERNAL_KEY` |
| [Auth Service](services/auth-service/README.md) | Manifest, Secret `auth-store`, `jwt-keys`, dan `auth-clients` | `HTTP_ADDR`, `JWT_PRIVATE_KEY_FILE`, `JWT_ISSUER`, `JWT_AUDIENCE`, `CLIENTS_FILE`, `REDIS_ADDR`, `REDIS_TIMEOUT`, `REDIS_PASSWORD`, `ACCESS_TOKEN_TTL`, `REFRESH_TOKEN_TTL` |
| [BMKG Mock](services/bmkg-mock/README.md) | Manifest dan Secret `mocks` | `HTTP_ADDR`, `GENERATION_INTERVAL`, `BMKG_FIXED_DELAY`, `BMKG_KEY_HASH` |
| [PVMBG Mock](services/pvmbg-mock/README.md) | Manifest dan Secret `mocks` | `HTTP_ADDR`, `GENERATION_INTERVAL`, `PVMBG_DELAY_MIN`, `PVMBG_DELAY_MAX`, `ADMIN_KEY_REQUIRED`, `PVMBG_TOKEN_HASH`, `ADMIN_KEY_HASH` |
| [Dashboard Updater](services/dashboard-updater/README.md), [Notifier](services/notifier/README.md), [Pemda Portal](services/pemda-portal/README.md) | Manifest | `HTTP_ADDR`, `SQLITE_PATH`, `KAFKA_BROKERS` |
| Notifier, jalur kritis dan stream peringatan | Manifest dan Secret `jwt-keys` | `KAFKA_CRITICAL_TOPIC`, `KAFKA_CRITICAL_GROUP_ID`, `JWT_PUBLIC_KEY_FILE`, `JWT_ISSUER`, `JWT_AUDIENCE`, `JWT_LEEWAY`, `ALERT_WINDOW`, `ALERT_RESEND_INTERVAL`, `ALERT_HEARTBEAT_INTERVAL`, `OTEL_EXPORTER_OTLP_ENDPOINT` |
| [feed-connector](services/feed-connector/README.md) | Manifest dan Secret `satellite-feed` | `HTTP_ADDR`, `KAFKA_BROKERS`, `KAFKA_TOPIC`, `KAFKA_INGEST_TOPIC`, `KAFKA_TRANSACTIONAL_ID`, `FEED_START_OFFSET`, `FEED_BATCH_SIZE`, `FEED_FLUSH_INTERVAL`, `FEED_IDLE_TIMEOUT`, `FEED_BACKOFF_MIN`, `FEED_BACKOFF_MAX`, `FEED_SESSION_INTERVAL`, `FEED_STATUS_INTERVAL`, `FEED_STALE_AFTER`, `FEED_DOWN_AFTER`, `OTEL_EXPORTER_OTLP_ENDPOINT`, serta `SATELLITE_BASE_URL` dan `SATELLITE_TOKEN` dari Secret |
| [fire-processor](services/fire-processor/README.md) | Manifest | `HTTP_ADDR`, `SQLITE_PATH`, `KAFKA_BROKERS`, `KAFKA_SOURCE_TOPIC`, `KAFKA_INGEST_TOPIC`, `FIRE_ALLOWED_LATENESS`, `FIRE_BATCH_SIZE`, `FIRE_STATS_INTERVAL`, `OTEL_EXPORTER_OTLP_ENDPOINT` |
| [sensor-adapter](services/sensor-adapter/README.md) | Manifest dan Secret `sensor-pantai` | `HTTP_ADDR`, `SENSOR_URL`, `CURSOR_PATH`, `KAFKA_BROKERS`, `KAFKA_CRITICAL_TOPIC`, `KAFKA_INGEST_TOPIC`, `SENSOR_REQUEST_TIMEOUT`, `SENSOR_POLL_INTERVAL`, `SENSOR_MIN_GAP`, `SENSOR_PAGE_SIZE`, `SENSOR_STATION_REFRESH`, `SENSOR_STATUS_INTERVAL`, `SENSOR_STALE_AFTER`, `SENSOR_BREAKER_FAILURES`, `SENSOR_BREAKER_OPEN_MIN`, `SENSOR_BREAKER_OPEN_MAX`, `SENSOR_QUALITIES`, `SENSOR_SEA_LEVEL_MIN_M`, `SENSOR_SEA_LEVEL_MAX_M`, `SENSOR_WAVE_MIN_M`, `SENSOR_WAVE_MAX_M`, `SENSOR_FUTURE_TOLERANCE`, `OTEL_EXPORTER_OTLP_ENDPOINT`, serta `SENSOR_TOKEN` dari Secret |
| Sensor Pantai (image asisten) | Manifest, Secret `sensor-pantai`, dan Secret opsional `sensor-pantai-exam` | `PANTAI_ADDR`, `PANTAI_PROFILE`, `PANTAI_SPEED`, `PANTAI_STATE_DIR`, `PANTAI_KEY_FILE`, serta `PANTAI_AUTH_TOKEN` dari Secret `sensor-pantai` (kunci `SENSOR_TOKEN`) |
| PostgreSQL (Spilo dan Patroni) | ConfigMap `patroni-config` dan Secret `postgres-superuser` | `KUBERNETES_ROLE_LABEL`, `PATRONI_KUBERNETES_LEADER_LABEL_VALUE`, `SPILO_CONFIGURATION`, dan variabel Spilo lain di [deploy/base/stores/postgres](deploy/base/stores/postgres), serta `PGPASSWORD_SUPERUSER` dan `PGPASSWORD_STANDBY` |
| Redis | Secret `auth-store` | `REDIS_PASSWORD` |
| Kafka | ConfigMap `kafka-config` | `KAFKA_DEFAULT_REPLICATION_FACTOR`, `KAFKA_MIN_INSYNC_REPLICAS`, `KAFKA_OFFSETS_TOPIC_REPLICATION_FACTOR`, `KAFKA_TRANSACTION_STATE_LOG_REPLICATION_FACTOR`, `KAFKA_TRANSACTION_STATE_LOG_MIN_ISR`, `KAFKA_MESSAGE_MAX_BYTES`, dan pengaturan listener KRaft di [deploy/base/kafka](deploy/base/kafka/kafka.yaml) |
| Job pembuat topik | Manifest | `KAFKA_BOOTSTRAP`, `KAFKA_REPLICATION_FACTOR`, `KAFKA_MIN_ISR`, `KAFKA_CATALOG_REPLICATION_FACTOR`, `KAFKA_CATALOG_MIN_ISR` |

Skrip pemasangan dan deploy membaca variabel berikut.

| Skrip | Variabel atau parameter |
| --- | --- |
| `scripts/cluster/create-vms.ps1` | `-Iso`, `-Only`, `-PublicKey`, `-Bridge`, `-Addresses`, `-PrefixLength` (bawaan 24), `-BaseFolder`, `-HostOnlyAdapter`, `-DiskMb` |
| `scripts/cluster/install-k3s.sh`, `join-node.sh` | `K3S_VERSION` (bawaan `v1.31.6+k3s1`), `FLANNEL_IFACE` (bawaan `enp0s8`) |
| `scripts/deploy/build-images.sh`, `load-catalog.sh` | `REGISTRY` (bawaan `ghcr.io/wwzfwz`), `TAG` (bawaan `milestone-2`) |
| `scripts/deploy/deploy.sh` | `AUDIT_TOKEN`, untuk mengganti token Audit dengan token dari asisten. Secret `satellite-feed` dibuat dari `env/satellite.env`, dan Secret `sensor-pantai` dari `env/sensor-pantai.env` atau token acak yang dibuat sekali |

### Konfigurasi load test

k6 berjalan native di laptop pertama, di luar pod aplikasi, dengan runner Python di `scripts/loadtest`. Token login dibagi antar VU oleh broker token, supaya 10.000 VU tidak menabrak batas login Auth Service. Rincian dan opsi lengkapnya ada di [panduan load test](scripts/loadtest/README.md).

| Skenario | Perintah | Konfigurasi |
| --- | --- | --- |
| Beban sustained (P2.6) | `py scripts/loadtest/run.py --output docs/evidence/m2-<tanggal>/load` | 10.000 VU, naik 60 detik lalu tahan 120 detik, jeda 1 detik per iterasi, gagal bila galat di luar 429 terkontrol mencapai 1% |
| Skala Aggregator selama beban (P2.6) | `py scripts/loadtest/scale_during_load.py --output docs/evidence/m2-<tanggal>/scale` | Aggregator diubah ke 3, 5, lalu 2 replika, satu langkah setiap 40 detik di dalam masa tahan |
| Throughput 1 dan 3 Aggregator (P2.7) | `py scripts/loadtest/throughput_ratio.py --output docs/evidence/m2-<tanggal>/throughput` | 150 VU selama 60 detik per jumlah replika, dengan batas laju Client API dinaikkan sementara supaya yang terukur adalah Aggregator |
| Ganti versi saat beban (P2.8) | `py scripts/loadtest/rolling_update.py --output docs/evidence/m2-<tanggal>/rolling --image <image-baru>` | Ganti image Aggregator lalu `rollout undo`, lulus hanya bila tidak ada satu pun permintaan gagal |

Semua perintah membutuhkan `API_URL=http://<alamat-node>:30080` dan `kubectl` yang mengarah ke cluster. k6 dengan 10.000 VU memakai sekitar 3,3 sampai 4,1 GB memori.

## Demo dan pengujian

Perintah di bagian ini dijalankan dari host yang memegang `KUBECONFIG`. Perintah yang menyentuh VM dijalankan di laptop tempat VM itu berada. Siapkan variabel berikut lebih dulu. Secret klien ada di `env/demo-clients.json` hasil bootstrap.

```sh
NS=sistem-informasi-kebencanaan-bnpb
ENTRY=http://192.168.56.11:30080
AUDIT_TOKEN=$(kubectl -n $NS get secret aggregator -o jsonpath='{.data.AUDIT_TOKEN}' | base64 -d)
token() { curl -s -d "grant_type=client_credentials&client_id=$1&client_secret=$2" $ENTRY/oauth/token | python -c 'import json,sys; print(json.load(sys.stdin)["access_token"])'; }
OPS=$(token bnpb-ops '<secret bnpb-ops>')
FIELD=$(token field-team '<secret field-team>')
```

### P1, penyimpanan terbagi

| Kriteria | Perintah | Yang diperiksa |
| --- | --- | --- |
| 1. Katalog dimuat tanpa satu node memegang semua data | `sh scripts/deploy/load-catalog.sh <katalog.csv> -format csv`, lalu `curl -H "Authorization: Bearer $AUDIT_TOKEN" "$ENTRY/internal/audit/location?hazard_id=<id>"` | Setiap HazardEvent hanya punya dua salinan di dua node, dan jumlah baris tiap shard berbeda-beda |
| 2. Ketidakmerataan dan lonjakan satu wilayah | `sh scripts/deploy/load-catalog.sh -count 5000 -spike-region "<wilayah>"`, lalu `kubectl top nodes` dan dashboard Grafana | Beban tiap node saat pemuatan dan saat lonjakan |
| 3. Baca lintas semua shard | `curl -H "Authorization: Bearer $OPS" "$ENTRY/v1/hazards?limit=50"` dan `curl -H "Authorization: Bearer $AUDIT_TOKEN" "$ENTRY/internal/audit/events?limit=50"` | Jawaban menggabungkan ketiga shard. Saat sebuah shard tidak terjangkau, `partial` bernilai `true` dan `unavailable_units` menyebut unitnya |
| 4. Node worker mati dan datanya hilang | Di host node itu: `VBoxManage controlvm bnpb-node-b poweroff`, lalu `VBoxManage unregistervm bnpb-node-b --delete`. Bandingkan `curl -H "Authorization: Bearer $AUDIT_TOKEN" "$ENTRY/internal/audit/checksum"` sebelum dan sesudahnya | Checksum sama dengan checksum asisten, Patroni menaikkan replica, dan permintaan tetap dijawab lengkap atau ditandai partial |
| 5. Node baru ikut menanggung data | `kubectl delete node node-b`, buat ulang VM dengan `create-vms.ps1 -Only b`, jalankan `join-node.sh` dengan huruf `b` (atau huruf baru seperti `d`), lalu `sh scripts/cluster/replace-node.sh b <huruf>` | Patroni menyalin shard ke node baru, broker baru bergabung, dan penulisan serta pembacaan tetap berjalan |
| 6. Tahan kehilangan node berikutnya | Ulangi kriteria 4 pada node lain setelah kriteria 5 selesai | Tidak ada HazardEvent yang hilang |
| 7. Dashboard analitik | Buka `http://<alamat-node-a>:30400` saat semua node hidup dan saat satu node worker dimatikan | Agregasi per jenis bahaya sama dengan hitungan Audit API, dan penanda belum lengkap tampil saat ada shard yang tidak terjangkau |

### P2, banyak instance Aggregator

| Kriteria | Perintah | Yang diperiksa |
| --- | --- | --- |
| 1. Minimal 3 instance di node berbeda | `kubectl -n $NS get pods -l app.kubernetes.io/name=aggregator -o wide` | Tiga pod berstatus Running di tiga node |
| 2. Tiap sumber diambil tepat sekali | `kubectl -n $NS logs -l app.kubernetes.io/name=aggregator --prefix \| grep poll_leader_acquired`, lalu `kubectl -n $NS logs deploy/bmkg-mock` | Satu leader per sumber, dan mock tidak menerima permintaan ganda dari instance berbeda |
| 3. Leader hilang | `kubectl -n $NS delete pod <pod-leader>` | Instance lain menjadi leader tanpa data ganda |
| 4. Jam satu node bergeser | Di node: `sudo timedatectl set-ntp false && sudo date -s "+45 seconds"`, lalu `sudo date -s "-75 seconds"`, dan pulihkan dengan `sudo timedatectl set-ntp true` | Tidak pernah ada dua instance yang berhasil menyimpan siklus polling yang sama. Leader lama ditolak broker (`poll_fenced` di log dan `bnpb_poll_fenced_total`) |
| 5. Node leader dibekukan | Di host node itu: `VBoxManage controlvm bnpb-node-b pause`, tunggu lebih dari `LEADER_SESSION_TIMEOUT`, lalu `VBoxManage controlvm bnpb-node-b resume` | Leader baru terpilih, dan leader lama yang bangun tidak bisa menulis |
| 6. Beban 10.000 VU sambil mengubah jumlah instance | `py scripts/loadtest/scale_during_load.py --output docs/evidence/m2-<tanggal>/scale` | Error rate di luar penolakan terkontrol di bawah 1% |
| 7. Throughput 3 instance dibanding 1 instance | `py scripts/loadtest/throughput_ratio.py --output docs/evidence/m2-<tanggal>/throughput` | Kelipatan throughput 3 instance terhadap 1 instance, dengan target minimal 2 kali |
| 8. Ganti versi saat beban berjalan | `py scripts/loadtest/rolling_update.py --output docs/evidence/m2-<tanggal>/rolling --image <image-baru>` | Tidak ada permintaan gagal selama ganti versi dan `rollout undo`. Hasil uji tanpa beban ada di [bukti 7 November](docs/evidence/m2-2026-11-07/README.md) |

### P3, pesan gagal dan laporan lapangan

Kebijakan perubahan skema (kriteria 1) menerima perubahan yang tidak mengubah arti data, dan menahan perubahan yang membuat sistem harus menebak.

| Perubahan | Perlakuan |
| --- | --- |
| Field baru ditambahkan | Diterima otomatis, disimpan di `attributes`, dan dicatat sebagai `schema_drift` di log |
| Urutan field atau spasi berubah | Diterima otomatis |
| Field wajib hilang, berganti nama, atau berganti tipe | Ditahan sebagai `parked` dengan alasan `schema_incompatible` |
| Nilai di luar rentang atau referensi tidak dikenal | Ditahan sebagai `parked` dengan alasan `invalid_value` atau `unknown_reference` |
| Body terpotong, terlalu dalam, bukan UTF-8, atau terlalu besar | Ditahan sebagai `parked`, disimpan utuh, dan pesan lain tetap diproses |

Perubahan yang ditahan diterima setelah dinyatakan di `SCHEMA_ADAPTATIONS`, lalu diproses ulang. Rinciannya ada di [ops](docs/api/ops.md).

Endpoint admin PVMBG Mock hanya bisa dicapai dari dalam cluster, jadi dibuka dulu dengan `kubectl -n $NS port-forward svc/pvmbg-mock 8082:8082`.

| Kriteria | Perintah | Yang diperiksa |
| --- | --- | --- |
| 1. Perubahan skema sesuai deklarasi | `curl -X POST localhost:8082/admin/schema-version -d '{"version":2}'` untuk field baru, serta `-d '{"mode":"rename"}'`, `'{"mode":"type_change"}'`, dan `'{"mode":"missing_field"}'` untuk perubahan tidak kompatibel | Field baru diterima otomatis. Perubahan tidak kompatibel menjadi `unprocessed` sesuai [ops](docs/api/ops.md) |
| 2. Pesan gagal tersimpan utuh | `curl -H "Authorization: Bearer $OPS" "$ENTRY/v1/ops/unprocessed?source=PVMBG"` dan `curl -H "Authorization: Bearer $OPS" "$ENTRY/v1/ops/unprocessed/<message_id>/payload"` | Payload asli, alasan, sumber, dan waktu terima |
| 3. Pesan rusak tidak menjatuhkan komponen | `curl -X POST localhost:8082/admin/schema-version -d '{"mode":"<truncated\|deep\|invalid_utf8\|oversized>"}'`, lalu `kubectl -n $NS get pods` | Tidak ada pod yang restart, dan data BMKG tetap masuk |
| 4. Proses ulang setelah sistem disesuaikan | Isi `SCHEMA_ADAPTATIONS` di ConfigMap `aggregator-config`, jalankan `kubectl -n $NS rollout restart deployment/aggregator`, lalu `curl -X POST -H "Authorization: Bearer $OPS" "$ENTRY/v1/ops/unprocessed/reprocess"` | Pesan berstatus `recovered` tanpa HazardEvent ganda |
| 5. Hanya BNPB Internal Ops | Ulangi permintaan kriteria 2 dengan token `media` atau `field-team` | Jawaban 403 |
| 6. Laporan 202 tidak hilang | `kubectl -n $NS scale deployment/aggregator --replicas=0`, kirim `curl -X POST -H "Authorization: Bearer $FIELD" -H "Content-Type: application/json" -d @laporan.json "$ENTRY/field-reports"` dua kali dengan `report_id` yang sama ([contoh body](docs/api/field-reports.md)), lalu kembalikan ke `--replicas=3` | Kedua kiriman dibalas 202, dan laporan tersimpan tepat sekali setelah Aggregator hidup |

### P4, feed satelit

Metrik layanan stream dibuka dengan `kubectl -n $NS port-forward deployment/feed-connector 8094:8094`, `deployment/fire-processor 8095:8095`, dan `deployment/aggregator 9000:9000`, masing-masing di terminal sendiri. Arti setiap metrik ada di [kontrak metrik](docs/api/metrics.md).

| Kriteria | Perintah | Yang diperiksa |
| --- | --- | --- |
| 1. Hotspot menjadi satu WILDFIRE | `curl -H "Authorization: Bearer $AUDIT_TOKEN" "$ENTRY/internal/audit/events?source=SATELIT&limit=20"` dan `curl localhost:8095/stats` | Satu kebakaran bisa berisi deteksi dari beberapa satelit (`attributes.satellites`), dan deteksi tunggal dilaporkan di `single_detections` |
| 2. Waktu satelit dan batas terlambat | `curl -s localhost:8095/stats` dan `curl -s localhost:8095/metrics \| grep bnpb_fire_late_detections_total` | Batas terlambat adalah `FIRE_ALLOWED_LATENESS` (6 jam). Deteksi yang melewatinya disimpan dan dihitung di `late_detections` |
| 3. Update dan retract memperbarui event yang ada | `curl -H "Authorization: Bearer $OPS" "$ENTRY/v1/hazards?type=WILDFIRE&limit=50"`, lalu baca satu kebakaran dengan `$ENTRY/v1/hazards/<id>` | `attributes.fire_status` bernilai `shrunk`, `retracted`, atau `merged` pada `hazard_id` yang sama, bukan event baru |
| 4. Percepatan 60 kali | Hapus pod konektor agar backlog diputar ulang dari offset terakhir, lalu pantau `curl -s localhost:8094/metrics \| grep -E "bnpb_feed_(offset\|latest_offset)"` dan `curl -s localhost:8095/metrics \| grep bnpb_fire_processing` | `bnpb_feed_offset` menyusul `bnpb_feed_latest_offset` dan `bnpb_fire_processing_lag_records` kembali mendekati 0. p95 dibaca dari `bnpb_ingest_lag_seconds{kind="canonical_hazard",source="SATELIT"}` di `localhost:9000/metrics` |
| 5. Pemroses mati di tengah proses | `curl -H "Authorization: Bearer $AUDIT_TOKEN" "$ENTRY/internal/audit/checksum?source=SATELIT"`, lalu `kubectl -n $NS delete pod -l app.kubernetes.io/name=fire-processor` dan `kubectl -n $NS logs deploy/fire-processor \| grep restored` | Pemroses melanjutkan dari offset yang tersimpan. `cmd/fire-replay` membuktikan bahwa input yang sama selalu menghasilkan berkas HazardEvent yang identik ([bukti](docs/evidence/m2-streams-2026-11-07/p4-reference.md)) |
| 6. Perbandingan dengan referensi | `AUDIT_TOKEN=$AUDIT_TOKEN python services/fire-processor/scripts/fire_compare.py --audit-url $ENTRY --reference <referensi.json>` | Selisih per kebakaran dan dugaan penyebabnya. Sebelum referensi asisten tersedia, `scripts/fire_reference.py` membangun referensi batch sendiri |
| 7. Feed live | `kubectl -n $NS logs -f deploy/feed-connector` dan `curl -s localhost:8094/metrics \| grep bnpb_feed_offset` | Offset terus naik dan HazardEvent SATELIT baru muncul di Audit API |
| 8. Putus dan menyambung | `kubectl -n $NS delete pod -l app.kubernetes.io/name=feed-connector`, lalu `kubectl -n $NS logs deploy/feed-connector \| grep feed_connect` | Konektor baru mulai dari offset tepat setelah yang terakhir di-commit, dan `bnpb_feed_gaps_total` tetap 0 |

### P5, Sensor Pantai

Metrik dibuka dengan `kubectl -n $NS port-forward deployment/sensor-adapter 8096:8096` dan `deployment/notifier 8092:8092`. Kontrak Sensor Pantai yang dipakai masih disimpulkan dari image, lihat [catatan P5](docs/laporan-m2/catatan-p5-sensor-pantai.md).

| Kriteria | Perintah | Yang diperiksa |
| --- | --- | --- |
| 1. Nol event kritis hilang dan p95 paling lama 5 detik | Perangkat Tim Lapangan menyambung dengan `curl -N -H "Authorization: Bearer $FIELD" -H "X-Device-ID: cli-1" $ENTRY/v1/alerts/stream` dan membalas tiap peringatan dengan `curl -X POST -H "Authorization: Bearer $FIELD" -H "X-Device-ID: cli-1" $ENTRY/v1/alerts/<alert_id>/receipt`. Rekonsiliasi dengan `curl localhost:8092/alerts?limit=1000` | Setiap event kritis (`bnpb_sensor_critical_published_total`) punya tanda terima, dan `bnpb_alert_delivery_seconds{path="critical"}` di `localhost:8092/metrics` memenuhi target ([kontrak peringatan](docs/api/alerts.md)) |
| 2. Pelanggar kontrak disisihkan | `curl -H "Authorization: Bearer $OPS" "$ENTRY/v1/ops/unprocessed?source=SENSOR_PANTAI"` dan `curl -s localhost:8096/metrics \| grep bnpb_sensor_violations_total` | Data pelanggar tersimpan di `unprocessed` beserta alasannya dan tidak menjadi HazardEvent |
| 3. Sumber lain tetap memenuhi latensi M1 | `kubectl -n $NS scale deployment/sensor-pantai --replicas=0`, lalu `curl -w '%{time_total}\n' -o /dev/null -H "Authorization: Bearer $OPS" "$ENTRY/v1/hazards?type=SEISMIC&limit=20"` atau skenario k6 di `scripts/loadtest` | Waktu jawab data BMKG tetap di bawah 300 ms |
| 4. Permintaan ke sensor tidak melonjak dan klien dijawab cepat | Saat Sensor Pantai mati: `curl localhost:8096/status` dan `curl -s localhost:8096/metrics \| grep bnpb_sensor_requests_total`, lalu `curl -w '%{time_total}\n' -H "Authorization: Bearer $OPS" "$ENTRY/v1/hazards?type=COASTAL&limit=5"`. Pulihkan dengan `--replicas=1` | Breaker terbuka dan hanya meloloskan satu probe, `short_circuited` bertambah, dan jawaban klien cepat dengan `sources` berstatus `DOWN` beserta `stale_since`. Setelah sensor kembali, breaker menutup sendiri |
| 5. Tim Lapangan tetap dilayani saat beban berlebih | Skenario k6 di `scripts/loadtest` dengan token Media dan Tim Lapangan | Permintaan Media ditolak terkontrol dengan 429 lebih dulu |
| 6. Kombinasi kegagalan tanpa intervensi | `kubectl exec -n tester-agent daemonset/tester-agent -- /app run practice <nama>` | Semua layanan pulih sendiri dalam window pemulihan |
| 7. Penjelasan berdasarkan bukti | Dashboard Grafana, `kubectl -n $NS logs deploy/sensor-adapter`, dan `kubectl -n $NS logs deploy/notifier \| grep <correlation_id>` | Status breaker, umur data, dan perjalanan satu event kritis dari `sensor-obs-<id>` sampai tanda terima |
| 8. Target keandalan | `curl -s localhost:8092/metrics \| grep -E "bnpb_alert_delivery_seconds\|bnpb_alerts_pending_receipt"` | Pemakaian error budget terhadap SLO 99% peringatan kritis terkonfirmasi dalam 5 detik dan 0 tanpa tanda terima |

### Bonus

| Bonus | Perintah | Yang diperiksa |
| --- | --- | --- |
| Node pada host fisik berbeda | `kubectl get nodes -o wide` dan tampilan VirtualBox di kedua laptop. Ukur jaringan antar-node dengan `ssh bnpb@<alamat-node-a> ping -c 20 <alamat-node-b>`. Putuskan jaringan sungguhan dengan mematikan Wi-Fi laptop kedua, lalu nyalakan lagi | node-b dan node-c berada di laptop kedua, dan latensi serta keterlambatan data antar-host tercatat. Mematikan Wi-Fi laptop kedua memutus dua node sekaligus, sehingga shard-2 tidak terjangkau dan Kafka berhenti menerima tulisan. Pembacaan shard-1 dan shard-3 tetap dijawab dengan `partial`, lalu sistem pulih sendiri setelah Wi-Fi kembali |
| Kapasitas yang menyesuaikan diri | Jalankan skenario k6 di `scripts/loadtest` sambil memantau `kubectl -n $NS get hpa client-api -w` dan `kubectl -n $NS get pods -l app.kubernetes.io/name=client-api -w` | Client API bertambah dari 2 sampai paling banyak 5 instance saat CPU melewati 70% dari request, lalu berkurang satu per menit setelah beban turun, tanpa permintaan gagal karena `preStop` 5 detik. Aggregator sengaja tidak memakai autoscaler, karena P2.6 mengubah jumlah instancenya secara manual |

### Pemulihan setelah pengujian

Kembalikan PVMBG Mock ke keadaan normal dengan `curl -X POST localhost:8082/admin/schema-version -d '{"mode":"none"}'` dan `-d '{"version":1}'`, kembalikan jumlah Aggregator dengan `kubectl -n $NS scale deployment/aggregator --replicas=3`, lalu jalankan ulang `sh scripts/deploy/deploy.sh demo` untuk mengembalikan ConfigMap dan manifest lain. Skrip reset dan rekonsiliasi yang lebih lengkap akan berada di `scripts/gameday/`.

## Kontribusi kelompok

| Anggota | Perancangan dan validasi | Implementasi |
| --- | --- | --- |
| **Dzaky Aurelia Fawwaz (13523065)** | Merancang arsitektur dan mekanisme penyelesaian P1 hingga P5 | Platform Kubernetes, shard, leader, ingest, Audit API, pesan gagal, feed satelit, Sensor Pantai, dan Notifier. |
| **Muhammad Alfansya (13523005)** | Membantu verifikasi dan validasi kesesuaian rancangan dengan spesifikasi | PVMBG Mock, observabilitas, Client API, CLI Tim Lapangan, dashboard analitik, serta load test dan game day. |

Tabel ini mengikuti pembagian tugas M2 dan diperbarui di akhir pengerjaan.

## Deklarasi penggunaan LLM

*Diisi oleh kelompok.*
