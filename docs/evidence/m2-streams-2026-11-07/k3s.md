# Uji layanan stream di k3s, 7 November 2026

Layanan stream dideploy ke cluster dua node (node-a dan node-b, VM VirtualBox di satu laptop) dengan overlay sementara `two-node` milik platform. Yang diterapkan hanya objek layanan stream, Notifier, Ingress `alert-stream`, dan NetworkPolicy Sensor Pantai; Aggregator dan komponen platform lain tidak diubah. Image dibangun dari branch `m2/streams` lalu diimpor ke node dengan `k3s ctr images import`. Ini belum topologi demo tiga node.

## Penempatan

| Pod | Node |
| --- | --- |
| fire-processor, Notifier | node-a |
| feed-connector, sensor-adapter, Sensor Pantai, Dashboard Updater, Pemda Portal | node-b |

Semua workload lolos `check-manifests.py`. Setelah ditambah layanan stream, request memori dari Lampiran B tetap muat: sebelum penambahan, node-a terpakai 73% dan node-b 58%.

## P4

| Pemeriksaan | Hasil |
| --- | --- |
| Lonjakan: konektor mulai dari offset 0 dengan backlog sekitar 882 ribu kejadian | Konektor menyusul `latest_offset` dalam sekitar 7 menit (15.03.06 sampai 15.10.14 UTC), sekitar 2.000 kejadian per detik. fire-processor mutakhir 21 detik setelah konektor selesai, jauh di bawah batas 60 detik. Keterlambatan pemrosesan puncaknya sekitar 96 detik selama lonjakan, dan tidak ada deteksi terlambat |
| p95 sampai HazardEvent tersimpan, jendela tunak 2 menit, dijumlah dari 3 instance Aggregator | SATELIT p50 ≤ 0,5 s dan p95 ≤ 10 s. SENSOR_PANTAI p50 ≤ 0,1 s dan p95 ≤ 10 s |
| Pod fire-processor dihapus | Pod pengganti siap dalam 6 detik di node yang sama dan melanjutkan dari offset Kafka 888273 yang tersimpan di hostPath |
| fire-processor dipaksa pindah ke node-b yang hostPath-nya kosong | State dibangun ulang dari offset 0 dalam 307 detik. Jumlah kebakaran SATELIT di Audit API sama persis dengan pemroses (13.948), jadi tidak ada kebakaran yang hilang atau ganda. Setelah penempatan dikembalikan, pod di node-a melanjutkan dari state lamanya |
| Pod feed-connector dihapus | Konektor baru mulai dari offset 888280, tepat setelah offset terakhir yang di-commit. `bnpb_feed_gaps_total` tetap 0 |

## P5

| Pemeriksaan | Hasil |
| --- | --- |
| Event kritis practice lewat Traefik ke klien uji Tim Lapangan | 3 dari 3 sampai dan dikonfirmasi. Dua yang pertama terbit sebelum klien tersambung. Yang ketiga butuh 15,1 detik karena tertahan di belakang sekitar 15 ribu peringatan biasa dari backlog feed di koneksi yang sama |
| Perbaikan: peringatan biasa dibatasi 20 per putaran dan tidak didorong langsung | Dengan perangkat baru yang menerima backlog yang sama (sekitar 8 peringatan biasa dikonfirmasi per detik), 5 event kritis uji yang disuntikkan ke `bnpb.coastal.critical.v1` dikonfirmasi dalam 3,1–4,5 detik sejak `received_at`. Sebagian besar waktu itu dipakai untuk menyalakan `kafka-console-producer`. Jarak `alert_raised` sampai tanda terima di log Notifier hanya 0,2–0,7 detik |
| Sensor Pantai dimatikan 71 detik (`--replicas=0`) | Breaker terbuka. Sensor hanya menerima 6 permintaan, sementara 56 siklus ditahan breaker. Client API tetap menjawab cepat: `type=COASTAL` 64 ms dan `type=SEISMIC` 40 ms. Setelah sensor kembali, breaker menutup sendiri dalam 10 detik |
| Pod Sensor Pantai dimulai ulang | Breaker terbuka selama pod belum siap, lalu menutup sendiri setelah 6 detik. Sensor memutar ulang observasi yang sama, sehingga `hazard_id`-nya sama dan Notifier tidak mengirim peringatan ganda |

## Catatan

- Image Aggregator di cluster masih versi sebelum perbaikan `source_status` (commit 9c85a0a). Akibatnya `sources` di Client API masih melaporkan `SENSOR_PANTAI` sebagai `DOWN` tanpa `stale_since`. Status akan benar setelah image Aggregator diperbarui.
- Jaeger belum terpasang di cluster, sehingga layanan menulis log `traces export ... no such host` tiap 5 detik. Span dibuang tanpa menghambat permintaan.
- RAM host tinggal 0,3–2,8 GB selama uji. node-a sempat berhenti sekitar 9 menit saat boot, sehingga perlu satu kali reset VM. Untuk mem-build ulang image Notifier, kedua VM di-savestate sekitar 2 menit lalu dilanjutkan, dan cluster pulih tanpa intervensi.
- Image Notifier, Dashboard Updater, dan Pemda Portal di cluster kini dibangun dari `m2/streams`.
