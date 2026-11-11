# observability

Metrik, trace, dan dashboard sesuai `docs/api/metrics.md`. Semua komponen dikunci di Node A
(`bnpb.io/node: a`), yang tidak dimatikan oleh skenario wajib, sehingga bukti saat node lain
hilang tetap tersimpan. Semua pod berlabel `role: other` dengan memori 128Mi/256Mi sesuai
Lampiran B dan PriorityClass `bnpb-best-effort`.

| Folder | Isi |
| --- | --- |
| [prometheus/](prometheus/) | Prometheus v2.55.1, RBAC baca node dan pod, konfigurasi scrape |
| [grafana/](grafana/) | Grafana 11.3.1, sumber data Prometheus dan Jaeger, NodePort 30300 |
| [jaeger/](jaeger/) | Jaeger all-in-one 1.62.0, OTLP di `jaeger-collector:4318`, UI di NodePort 30686 |

## Prometheus

Tiga job scrape:

| Job | Sumber | Isi |
| --- | --- | --- |
| `pods` | Pod di namespace aplikasi yang beranotasi `prometheus.io/scrape: "true"` | Semua metrik `bnpb_*`, ditambah label `pod`, `node`, `role`, dan `app` |
| `kubelet` | Kubelet tiap node lewat proxy API server | Pemakaian volume per node untuk sebaran data P1.1 |
| `cadvisor` | cAdvisor tiap node lewat proxy API server | CPU, memori, jaringan, dan tulis disk per container dan per node (`id="/"`) untuk beban node P1.2 |

Kubelet dan cAdvisor dibaca lewat API server, sehingga tidak perlu membuka port 10250 node
maupun memasang node-exporter. Metrik keduanya disaring ke yang dipakai dashboard saja, karena
setiap seri memakan memori di dalam batas 256Mi. Retensi 24 jam atau 200MB, di `emptyDir`.

Prometheus dibaca lewat Service `prometheus:9090`. NetworkPolicy
`prometheus-scrapes-everything` di `deploy/base/platform/` mengizinkan pod berlabel
`app.kubernetes.io/name: prometheus` membaca `/metrics` semua pod.

## Alert

Aturan alert ada di [prometheus/alerts.yaml](prometheus/alerts.yaml) dan dievaluasi Prometheus tanpa
Alertmanager. Alert yang menyala tampil di panel "Alert yang menyala" pada dashboard Game Day dan di
`/alerts` Prometheus. Label `priority` bernilai P1 (tangani sekarang), P2 (dalam beberapa menit), atau P3
(setelah latihan), dan anotasi `runbook` menunjuk playbook di `docs/runbook/`.

## Grafana

Dibuka di `http://<alamat-node>:30300`. Pengunjung langsung masuk sebagai Viewer tanpa login,
supaya anggota mana pun bisa membaca dashboard saat game day. Login admin memakai password dari
Secret opsional `grafana-admin` (kunci `GF_SECURITY_ADMIN_PASSWORD`). Bila Secret itu belum ada,
Grafana memakai password bawaan `admin`, jadi Secret wajib dibuat sebelum cluster dibuka ke
jaringan bersama.

Sumber data diprovisikan dari [grafana/datasources.yaml](grafana/datasources.yaml) dengan UID
tetap `prometheus` dan `jaeger`, sehingga dashboard bisa merujuknya. Grafana tidak mengunduh
plugin dan tidak memeriksa pembaruan, karena node bisa saja tanpa internet.

NetworkPolicy di [grafana/grafana.yaml](grafana/grafana.yaml) membuka port 3000 Grafana dan
mengizinkan Grafana membaca Prometheus di port 9090.

Dashboard diprovisikan dari file JSON di [grafana/dashboards/](grafana/dashboards/) ke folder
BNPB di Grafana. Perubahan lewat UI tidak disimpan, jadi ubah file JSON-nya lalu deploy ulang.

| Dashboard | Isi |
| --- | --- |
| [Layanan BNPB](grafana/dashboards/services.json) (`bnpb-services`) | Per layanan: throughput, error rate 5xx, latensi p95, penolakan 429, kode status, dan target scrape yang hidup. Per rute: throughput dan p95. Dependensi keluar: p95 dan kegagalan per dependensi, serta Kafka. Sumber daya: memori dan CPU per pod dan per node. Pilihan `Layanan` di atas menyaring semua panel |
| [Game Day BNPB](grafana/dashboards/game-day.json) (`bnpb-game-day`) | Satu layar untuk menjelaskan kegagalan saat game day: SLO peringatan kritis (tiba dalam 5 detik, sisa error budget, belum dikonfirmasi), salinan sehat per shard, leader per sumber, siklus fenced, lag ingest, pesan gagal, outbox, breaker dan umur data Sensor Pantai, ketertinggalan feed, tunda fire-processor, penolakan admission, dan alert yang menyala |

Error rate hanya menghitung 5xx. Penolakan terkontrol 429 ditampilkan di panel sendiri, karena
spesifikasi memisahkan keduanya pada P2.6 dan P5.5.

## Jaeger

Semua layanan mengirim span lewat OTLP HTTP ke `http://jaeger-collector:4318`, alamat yang
sudah dipakai `OTEL_EXPORTER_OTLP_ENDPOINT` di manifest aplikasi. Port gRPC 4317 juga dibuka
untuk klien yang memakainya. UI dan API query ada di `jaeger-query:16686`, dibaca Grafana dan
dibuka di browser lewat `http://<alamat-node>:30686`.

Trace disimpan di memori dengan batas 20.000 trace dan `GOMEMLIMIT=200MiB`, supaya pod tetap
di bawah 256Mi. Trace hilang bila pod Jaeger mulai ulang. Ini batasan yang disadari: Jaeger
berada di Node A, yang tidak dimatikan skenario wajib, dan bukti trace diambil saat skenario
berjalan. Selama load test, rasio sampling diturunkan lewat `OTEL_TRACES_SAMPLER_ARG` sesuai
`docs/api/metrics.md`.

NetworkPolicy di [jaeger/jaeger.yaml](jaeger/jaeger.yaml) mengizinkan semua pod di namespace
mengirim ke port 4317 dan 4318, serta membuka port 16686 untuk Grafana dan browser.

## Verifikasi

```sh
kubectl kustomize deploy/base/observability | python scripts/deploy/check-manifests.py
kubectl -n sistem-informasi-kebencanaan-bnpb port-forward svc/prometheus 9090
```

Lalu buka `http://localhost:9090/targets`: target `pods`, `kubelet`, dan `cadvisor` harus `UP`.
Di Grafana, menu Connections → Data sources → Prometheus → Test harus berhasil. Di Jaeger UI,
daftar Service harus memuat `aggregator`, `pvmbg-mock`, `bmkg-mock`, dan `auth-service` setelah
ada polling dan login.
