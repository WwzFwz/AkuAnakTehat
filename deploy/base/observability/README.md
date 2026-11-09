# observability

Metrik, trace, dan dashboard sesuai `docs/api/metrics.md`. Semua komponen dikunci di Node A
(`bnpb.io/node: a`), yang tidak dimatikan oleh skenario wajib, sehingga bukti saat node lain
hilang tetap tersimpan. Semua pod berlabel `role: other` dengan memori 128Mi/256Mi sesuai
Lampiran B dan PriorityClass `bnpb-best-effort`.

| Folder | Isi |
| --- | --- |
| [prometheus/](prometheus/) | Prometheus v2.55.1, RBAC baca node dan pod, konfigurasi scrape |
| [grafana/](grafana/) | Grafana 11.3.1, sumber data Prometheus dan Jaeger, NodePort 30300 |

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

## Verifikasi

```sh
kubectl kustomize deploy/base/observability | python scripts/deploy/check-manifests.py
kubectl -n sistem-informasi-kebencanaan-bnpb port-forward svc/prometheus 9090
```

Lalu buka `http://localhost:9090/targets`: target `pods`, `kubelet`, dan `cadvisor` harus `UP`.
Di Grafana, menu Connections → Data sources → Prometheus → Test harus berhasil.
