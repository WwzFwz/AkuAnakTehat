# Bukti 14 November 2026: uji dua node di satu laptop

[Indeks bukti](../)

Sesi ini menjalankan uji M2 yang tidak membutuhkan tiga node. node-b berada di laptop kedua dan jaringan antar-laptop di eduroam hanya mengalirkan sekitar 50 KB/s, jadi node-b dikeluarkan dari cluster dan uji berjalan di node-a dan node-c yang sama-sama berada di laptop Dzaky. Hasil di sini **bukan** bukti P1.4 sampai P1.6, P2.4, P2.5, uji 10.000 VU, maupun bonus node di host berbeda.

## Lingkungan

| Node | VM | Alamat cluster | RAM VM | vCPU |
| --- | --- | --- | --- | --- |
| node-a | `bnpb-node-a` | 192.168.77.11 | 5 GiB | 4 |
| node-c | `bnpb-node-c` | 192.168.77.13 | 3,5 GiB | 3 |

Kedua VM memakai adaptor *bridged* ke Wi-Fi dengan subnet privat 192.168.77.0/24, karena alamat statis di subnet eduroam bentrok dengan perangkat lain dalam hitungan menit. Laptop menjangkau cluster lewat *port forwarding* NAT VirtualBox di 127.0.0.1 (6443 dan NodePort 30080, 30300, 30400, 30686). VirtualBox 7.2.2 berjalan di atas Hyper-V (mode NEM), k3s v1.31.6+k3s1, Ubuntu 24.04.5.

Deploy memakai overlay sementara `deploy/overlays/two-node-ac`, yaitu `two-node` dengan shard 1 di node a dan c, shard 2 di node c, dan shard 3 di node a. Setiap node memegang dua dari tiga shard. Kafka berjalan dengan dua broker dan *replication factor* 2.

## Ringkasan hasil

| Kriteria | Hasil | File |
| --- | --- | --- |
| P1.1 sebaran | Katalog sintetis 30.000 gempa (`-seed 42`) tersimpan dalam sekitar 9 menit. Dari 66.669 HazardEvent, node-a memegang 66,5% dan node-c 67,2%. Tidak ada node yang memegang semua data | `distribution-*.json`, `p1-catalog-load.txt` |
| P1.2 lonjakan satu wilayah | 5.000 gempa di Selatan Jawa terbagi 1.657, 1.687, dan 1.691 ke shard 1, 2, dan 3. CPU node-a 77% dan node-c 53% selama penyimpanan | `p1-spike.txt`, `p1-top-after-catalog.txt` |
| P1.3 baca lintas shard | Saat shard 2 mati, Audit API menjawab 200 dengan `partial: true` dalam 0,55 detik. Client API menjawab 503 setelah 1,52 detik. Setelah perbaikan, 4 dari 6 permintaan dijawab 200 `partial` dalam 0,58 detik dan 2 masih 503 | `p1-read*.txt` |
| P2.1 tiga instance | Tiga Aggregator berjalan, dua di node-c dan satu di node-a. Belum di tiga node | `p2-leader.txt` |
| P2.2 satu leader per sumber | Satu leader untuk BMKG dan satu untuk PVMBG. Jeda permintaan ke BMKG Mock bermedian 2,11 detik. Satu jeda 0,29 detik berasal dari pod leader yang sama. Tidak ada `source_ref_id` ganda lintas shard | `p2-leader.txt` |
| P2.3 leader hilang | Pod leader BMKG dihapus, pod lain menjadi leader pada detik yang sama, jeda polling terpanjang 2,65 detik, tanpa data ganda | `p2-failover.txt` |
| P2.7 throughput | Dengan 30 VU, satu Aggregator melayani 99 permintaan per detik tanpa galat. Pengukuran tiga Aggregator tidak sah karena node-c membeku di tengah uji | `throughput-30vu/` |
| P2.8 ganti versi saat beban | Pada 40 VU, 5 dari 5.898 permintaan gagal (0,08%), semuanya *timeout* 1,5 detik saat rollout dan saat `rollout undo`. Belum lulus | `rolling-40vu-idle/` |
| P3.1 perubahan skema | Field baru `confidence_level` diterima dan dicatat `schema_drift`. `rename`, `type_change`, dan `missing_field` ditahan sebagai `schema_incompatible` | `p3-schema.txt` |
| P3.2 pesan tersimpan utuh | Payload asli, alasan, sumber, dan waktu terima bisa dibaca lewat Client API | `p3-schema.txt` |
| P3.3 pesan rusak | `truncated`, `deep`, `invalid_utf8`, dan `oversized` ditahan, tidak ada pod yang restart, dan data BMKG tetap masuk | `p3-schema.txt` |
| P3.4 proses ulang | Setelah `SCHEMA_ADAPTATIONS` diisi, 30 pesan `rename` dan `type_change` pulih tanpa data ganda. Pesan tanpa `volcano_id` dan body rusak tetap tertahan. Lewat Client API proses ulang belum berhasil, lihat temuan | `p3-reprocess.txt` |
| P3.5 hanya BNPB Internal Ops | Media 403, Tim Lapangan 403, BNPB Ops 200 | `p3-access.txt` |
| P3.6 laporan 202 tidak hilang | Dua kiriman dengan `report_id` sama dibalas 202 saat Aggregator berjumlah 0, lalu tersimpan tepat sekali setelah Aggregator hidup | `p3-field-report.txt` |
| P5.1 peringatan kritis | Ketiga peringatan kritis di Notifier punya tanda terima. Ketiganya dibuat sebelum perangkat tersambung, jadi SLO 5 detik belum terukur | `alerts.json`, `receipts.jsonl` |
| P5.2 pelanggar kontrak | Tidak ada data pelanggar selama sesi, jadi belum terbukti | `p5-breaker.txt` |
| P5.3 sumber lain tetap cepat | Saat Sensor Pantai mati, `GET /v1/hazards?type=SEISMIC` dijawab dalam 20 sampai 43 ms | `p5-breaker.txt` |
| P5.4 breaker | Breaker terbuka setelah 6 galat, lalu hanya satu *probe* per menit sementara 60 permintaan dipotong. COASTAL dijawab 200 dalam 21 ms dengan `DOWN` dan `stale_since`. Breaker menutup sendiri setelah sensor kembali | `p5-breaker.txt` |
| Bonus kapasitas | HPA Client API naik dari 3 ke 4 lalu 5 saat CPU melewati 70%, lalu turun satu per menit kembali ke 3 | `hpa.txt` |

## Temuan dan perbaikan

1. **Client API 503 saat satu shard mati.** Aggregator membaca data lalu status sumber secara berurutan, dan keduanya menunggu shard yang mati, sehingga total waktunya melewati batas 1,5 detik Client API. Perbaikan di `services/aggregator/internal/application/query/service.go` membaca status sumber bersamaan dengan data, dengan tes yang gagal pada kode lama. Sebagian permintaan masih memakan 1,5 detik di dalam Aggregator, dan penyebabnya belum ditemukan.
2. **Polling PVMBG berhenti setelah *fence*.** Saat produser periode lama menolak instance yang masih memegang partisi kontrol, loop polling berhenti tetapi partisi tetap di instance itu, sehingga tidak ada yang mem-*poll* PVMBG selama lebih dari 4 menit (`p2-leader.txt`). Perbaikan di `internal/adapter/inbound/kafka/leader_election.go` menjalankan ulang loop setelah `POLL_RESET_BACKOFF`, dengan tes yang gagal pada kode lama. Setelah image perbaikan dipasang, PVMBG kembali di-*poll*.
3. **Proses ulang lewat Client API.** Proses ulang bersifat sinkron sehingga 126 pesan melewati batas 1,5 detik Client API. Dengan `limit` kecil, sepuluh pesan tertua yang tidak bisa dipulihkan terpilih terus, sehingga `remaining` tidak pernah turun. Belum diperbaiki.
4. **Sistem runtuh tanpa penolakan terkendali.** Pada 40 VU tidak ada galat (p95 117 ms, sekitar 34 permintaan per detik). Pada 100 VU 96% permintaan gagal dengan 503 karena *timeout*, tanpa satu pun 429. Kapasitas ini dibatasi dua VM di satu laptop, tetapi perilaku runtuhnya relevan untuk P5.5.
5. **Rollout masih menjatuhkan permintaan.** Kegagalan P2.8 berasal dari panggilan Client API ke Aggregator yang menunggu penuh 1,5 detik pada pod yang sedang berhenti. *Retry* tidak membantu karena percobaan pertama menghabiskan seluruh batas waktu.
6. **Env lokal versi M1.** `env/aggregator.env` belum memuat `ANALYTICS_KEY` dan `AUDIT_TOKEN`, dan `env/clients.json` belum memuat scope M2, sehingga deploy pertama gagal di Aggregator dan rute ops ditolak. Keduanya dilengkapi secara manual di berkas lokal tanpa mengganti nilai yang ada.

Image perbaikan `ghcr.io/wwzfwz/akuanaktehat-aggregator:fix-20261114` dibuat dengan menambah satu layer berisi binary `service` baru di atas image `milestone-2`, karena Docker tidak muat di memori laptop selama dua VM berjalan. Image ini dipakai untuk P2.8 dan untuk uji sesudah pukul 04:42 UTC.

## Kestabilan host

node-c menjadi NotReady empat kali (sekitar 04:02, 04:10 sampai 04:16, 04:55, dan 05:13 UTC). Log kernelnya berisi *RCU stall* walaupun CPU host hanya terpakai sekitar 26%, jadi penyebabnya penjadwalan VirtualBox di atas Hyper-V, sama seperti node-b pada [7 November](../m2-2026-11-07/README.md). Uji yang terkena adalah pembacaan shard 2 pertama, P2.7 tiga Aggregator, dan proses ulang P3.4 pertama. Hasilnya disimpan apa adanya dan tidak dipakai sebagai bukti lulus. Uji beban 200 VU (`rolling-200vu`) dan 40 VU tepat sesudah beban berlebih (`rolling-40vu-after-overload`) juga disimpan sebagai catatan, bukan bukti P2.8.
