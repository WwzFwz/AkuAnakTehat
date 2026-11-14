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

## Image yang diuji

Docker tidak muat di memori laptop selama dua VM berjalan, jadi image perbaikan dibuat dengan menambah satu layer berisi binary `/service` baru di atas image `milestone-2`, lalu diimpor ke kedua node. Isi setiap image diperiksa sebelum dipakai dengan membandingkan hash binary lokal, binary di image, dan binary di pod.

| Waktu (UTC) | Aggregator | Client API | Catatan |
| --- | --- | --- | --- |
| sampai 05:37 | kode `milestone-2` | kode `milestone-2` | Image `fix-20261114` dan `fix-20261114b` ternyata masih berisi binary lama, karena Git Bash mengubah path `/service` saat layer dibuat. Semua hasil sebelum 05:37 adalah kode lama |
| 05:37 | `fix-20261114c` | `fix-20261114c` | Pertama kali kode perbaikan berjalan |
| 05:41 | `fix-20261114d` | `fix-20261114c` | Salinan shard yang tidak menjawab dilewati |
| 05:53 | `fix-20261114d` | `fix-20261114d` | Slot adaptif disetel ulang |
| 06:04 dan 06:09 | `fix-20261114e`, lalu `f` | `fix-20261114d` | Perbaikan bertahap proses ulang. Uji P2.8, P3.4, dan P5.5 terakhir memakai `f` dan `d` |

## Ringkasan hasil

| Kriteria | Hasil | File |
| --- | --- | --- |
| P1.1 sebaran | Katalog sintetis 30.000 gempa (`-seed 42`) tersimpan dalam sekitar 9 menit. Dari 66.669 HazardEvent, node-a memegang 66,5% dan node-c 67,2%. Tidak ada node yang memegang semua data | `distribution-*.json`, `p1-catalog-load.txt` |
| P1.2 lonjakan satu wilayah | 5.000 gempa di Selatan Jawa terbagi 1.657, 1.687, dan 1.691 ke shard 1, 2, dan 3. CPU node-a 77% dan node-c 53% selama penyimpanan | `p1-spike.txt`, `p1-top-after-catalog.txt` |
| P1.3 baca lintas shard | Lulus setelah perbaikan. Saat shard 2 mati, 8 dari 8 permintaan `/v1/hazards` dijawab 200 dengan `partial: true` dan `unavailable_units: ["shard-2"]` dalam 0,06 sampai 0,57 detik. Dengan kode lama jawabannya 503 setelah 1,52 detik, sedangkan Audit API sudah benar | `p1-read-after-fix.txt`, `p1-read.txt`, `p1-read-timing.txt` |
| P2.1 tiga instance | Tiga Aggregator berjalan, dua di node-c dan satu di node-a. Belum di tiga node | `p2-leader.txt` |
| P2.2 satu leader per sumber | Satu leader untuk BMKG dan satu untuk PVMBG. Jeda permintaan ke BMKG Mock bermedian 2,11 detik. Satu jeda 0,29 detik berasal dari pod leader yang sama. Tidak ada `source_ref_id` ganda lintas shard | `p2-leader.txt` |
| P2.3 leader hilang | Pod leader BMKG dihapus, pod lain menjadi leader pada detik yang sama, jeda polling terpanjang 2,65 detik, tanpa data ganda | `p2-failover.txt` |
| P2.7 throughput | Tidak terukur. Satu Aggregator melayani 82 sampai 99 permintaan per detik pada 30 VU, tetapi node-c membeku di tengah pengukuran tiga Aggregator pada ketiga percobaan | `throughput-30vu-node-c-stalled*` |
| P2.8 ganti versi saat beban | Lulus setelah perbaikan. Pada 40 VU, 0 dari 6.119 permintaan gagal selama rollout ke versi lain dan `rollout undo`. Dengan kode lama 5 dari 5.898 permintaan gagal | `rolling-40vu-after-fix/`, `rolling-40vu-idle/` |
| P3.1 perubahan skema | Field baru `confidence_level` diterima dan dicatat `schema_drift`. `rename`, `type_change`, dan `missing_field` ditahan sebagai `schema_incompatible` | `p3-schema.txt` |
| P3.2 pesan tersimpan utuh | Payload asli, alasan, sumber, dan waktu terima bisa dibaca lewat Client API | `p3-schema.txt` |
| P3.3 pesan rusak | `truncated`, `deep`, `invalid_utf8`, dan `oversized` ditahan, tidak ada pod yang restart, dan data BMKG tetap masuk | `p3-schema.txt` |
| P3.4 proses ulang | Lulus setelah perbaikan. Lewat Client API dengan `limit` 10, 14 panggilan menghabiskan antrean sampai `remaining` 0 dan memulihkan 63 pesan tanpa data ganda. Pesan tanpa `volcano_id` dan body rusak tetap tertahan, sesuai kebijakan | `p3-reprocess-after-fix.txt` |
| P3.5 hanya BNPB Internal Ops | Media 403, Tim Lapangan 403, BNPB Ops 200 | `p3-access.txt` |
| P3.6 laporan 202 tidak hilang | Dua kiriman dengan `report_id` sama dibalas 202 saat Aggregator berjumlah 0, lalu tersimpan tepat sekali setelah Aggregator hidup | `p3-field-report.txt` |
| P5.1 peringatan kritis | Tidak ada peringatan kritis yang terlewat: ketiga peringatan kritis diterima ketiga perangkat (`cli-1`, `cli-2`, `cli-3`). SLO 5 detik belum terukur. Profil practice hanya punya tiga observasi kritis dengan stasiun dan waktu simulasi yang sama untuk seed apa pun, jadi sensor yang diulang menghasilkan `hazard_id` yang sama dan Notifier dengan benar tidak membuat peringatan baru | `alerts.json`, `receipts.jsonl`, `p5-alerts/` |
| P5.2 pelanggar kontrak | Belum terbukti di cluster. Profil practice tidak mengirim item pelanggar selama sesi, dan pemisahannya hanya teruji di tes unit sensor-adapter | `p5-breaker.txt` |
| P5.6 kombinasi kegagalan | Lima skenario practice Tester Agent dijalankan: `kill-leader`, `kill-store`, `schema`, `partition`, dan `clock-skew`. Setelah setiap skenario semua pod kembali Ready kecuali fire-processor (lihat temuan 7), API menjawab 200, polling BMKG dan PVMBG tidak berhenti, dan tidak ada data ganda. Saat partisi, dua permintaan BMKG berjarak 0,61 detik berasal dari leader yang sama. `wipe-node` tidak dijalankan karena shard 2 dan 3 hanya punya satu salinan di dua node | `practice/` |
| P5.7 penjelasan dari bukti | Satu correlation ID menghubungkan polling BMKG Mock (07:17:34,790), Aggregator, `outbox_published`, ketiga konsumer, dan `alert_raised` di Notifier (07:17:35,602). Tanda terima memakai correlation ID `alert-<id>`, jadi sambungannya lewat `hazard_id` | `p5-trace.txt` |
| P5.8 target keandalan | `bnpb_alerts_pending_receipt` bernilai 90.560 karena hampir sepanjang sesi tidak ada perangkat yang tersambung, dan histogram waktu kirim kosong setelah Notifier restart. Error budget belum bisa dihitung dari sesi ini | `p5-notifier-metrics.txt` |
| P5.3 sumber lain tetap cepat | Saat Sensor Pantai mati, `GET /v1/hazards?type=SEISMIC` dijawab dalam 20 sampai 43 ms | `p5-breaker.txt` |
| P5.4 breaker | Breaker terbuka setelah 6 galat, lalu hanya satu *probe* per menit sementara 60 permintaan dipotong. COASTAL dijawab 200 dalam 21 ms dengan `DOWN` dan `stale_since`. Breaker menutup sendiri setelah sensor kembali | `p5-breaker.txt` |
| P5.5 Tim Lapangan saat beban berlebih | Lulus setelah perbaikan. Dengan 200 VU Media, 106 dari 106 permintaan Tim Lapangan dijawab 200 (rata-rata 0,21 detik). Media mendapat 3.758 penolakan 429 terkendali dan galat di luar 429 hanya 0,29%. Slot Client API turun ke 20 di instance yang penuh. Dengan kode lama 100 VU Tim Lapangan sudah runtuh dengan 96% galat 503 | `p5-overload-media-200vu/`, `baseline-100/` |
| Bonus kapasitas | HPA Client API naik dari 3 ke 4 lalu 5 saat CPU melewati 70%, lalu turun satu per menit kembali ke 3 | `hpa.txt` |

## Temuan dan perbaikan

1. **Baca saat satu shard mati.** Aggregator membaca data lalu status sumber secara berurutan, dan keduanya menunggu shard yang mati. Shard yang mati juga tidak menolak koneksi, sehingga setiap permintaan membayar penuh batas waktunya. Perbaikannya membaca status sumber bersamaan dengan data (`query/service.go`), lalu melewati salinan shard yang baru saja tidak menjawab selama 2 detik sebelum satu permintaan mencobanya lagi (`postgres/read.go`).
2. **Polling berhenti setelah *fence*.** Saat produser periode lama menolak instance yang masih memegang partisi kontrol, loop polling berhenti tetapi partisi tetap di instance itu. Pada sesi ini PVMBG tidak di-*poll* lebih dari 4 menit (`p2-leader.txt`). Perbaikan di `kafka/leader_election.go` menjalankan ulang loop setelah `POLL_RESET_BACKOFF`. Perbaikan ini teruji di tes unit, tetapi belum teramati di cluster karena *fence* tidak muncul lagi setelah image baru dipasang.
3. **Retry Client API.** Percobaan pertama ke Aggregator memakai seluruh 1,5 detik, sehingga percobaan kedua tidak punya waktu saat pod Aggregator sedang berhenti. Kini percobaan pertama memakai 60% batas waktu dan percobaan kedua membuka koneksi baru.
4. **Proses ulang lewat Client API.** Rute ops memakai *transport* yang batas tunggu header-nya 1,5 detik, sehingga batas 2 menit untuk proses ulang tidak pernah berlaku. Antrean juga tidak maju karena baris yang sama terpilih lagi, baris yang tidak berubah tidak dicatat sudah dicoba, dan baris yang diklaim berlebih tertahan lease satu menit. Ketiganya diperbaiki di `client-api` dan `postgres/unprocessed_repository.go`.
5. **Beban berlebih.** Batas slot Client API statis 100 per instance, jauh di atas kemampuan Aggregator di lingkungan ini, sehingga semua permintaan antre sampai *timeout*. Kini slot menyesuaikan diri: *timeout*, 429, atau 503 dari Aggregator memotongnya separuh, dan setiap sukses menambahnya pelan. Media kehilangan slot lebih dulu. Nilainya terbaca di `bnpb_admission_limit`.
6. **Env lokal versi M1.** `env/aggregator.env` belum memuat `ANALYTICS_KEY` dan `AUDIT_TOKEN`, dan `env/clients.json` belum memuat scope M2, sehingga deploy pertama gagal di Aggregator dan rute ops ditolak (`p3-schema-ops-scope-missing.txt`). Keduanya dilengkapi secara manual di berkas lokal tanpa mengganti nilai yang ada.
7. **State fire-processor membengkak (belum diperbaiki).** Setelah sekitar 2,5 jam, `fire.db` berukuran 1,1 GB dengan 4,78 juta deteksi dan 636 ribu grup, karena grup yang melewati batas keterlambatan tidak pernah dibuang. Pemulihan saat start melewati batas 10 detik, sehingga fire-processor terjebak *crash loop* sejak sekitar 05:57. Ini perlu ditangani di P4.
8. **Sensor-adapter berhenti menerima data setelah Sensor Pantai restart.** Sensor yang mulai dengan state kosong menomori cursor dari nol, sehingga cursor tersimpan (`{"o":3314}`) menunjuk melewati semua datanya dan setiap jawaban kosong. Sejak uji P5.4 pukul 05:09, data COASTAL tidak lagi segar (`p5-alerts-adapter-stuck/`). Jam simulasi `generated_at` sensor mundur saat restart, jadi adapter kini menyimpan jam itu bersama cursor dan membaca lagi dari awal bila jamnya mundur. Cursor lama tanpa jam dibaca dari awal sekali. Setelah image `sensor-adapter:fix-20261114` dipasang, adapter mencatat `sensor_restarted` dan data kembali segar.
9. **Tester Agent tidak bisa menjalankan dua skenario.** `schema` mencari Service berlabel `role=mock`, padahal label itu hanya ada di pod, jadi Service PVMBG Mock kini diberi label tersebut. `partition` memerlukan `iptables` di host, tetapi `/usr/sbin/iptables` di Ubuntu adalah link absolut ke `/etc/alternatives`, yang putus bila dilihat dari `/host` di dalam container agen. `create-vms.ps1` kini memasang `iptables` dan membuat link relatif ke `iptables-nft`, dan kedua node diubah dengan cara yang sama.
10. **Perangkat yang baru tersambung tertinggal di antrean.** Notifier mengirim peringatan dari yang tertua, dan `field-cli` mengirim tanda terima satu per satu sekitar 2 per detik, jadi `cli-3` baru menyelesaikan 1.750 dari lebih 100 ribu peringatan selama 15 menit. Peringatan kritis yang muncul saat itu perlu dipastikan tidak tertahan di belakang antrean ini.
11. **Notifier restart 12 kali.** Setiap restart berawal dari `offset_commit_failed` saat Kafka di node-c tidak terjangkau. Proses berhenti dan mengulang offset terakhir sesuai [kontrak konsumer](../../api/consumers.md), jadi tidak ada peringatan yang hilang, tetapi histogram waktu kirim ikut kosong.

## Kestabilan host

node-c menjadi NotReady setidaknya tujuh kali (sekitar 04:02, 04:10 sampai 04:16, 04:55, 05:13, 05:49, dan dua kali saat uji P2.7). Log kernelnya berisi *RCU stall* walaupun CPU host hanya terpakai sekitar 26%, jadi penyebabnya penjadwalan VirtualBox di atas Hyper-V, sama seperti node-b pada [7 November](../m2-2026-11-07/README.md). Hasil yang terkena disimpan dengan akhiran `node-c-stalled` dan tidak dipakai sebagai bukti lulus. Hasil kode lama dan percobaan perantara juga disimpan apa adanya: `p1-read-old-image.txt`, `p1-read-client-split-only.txt`, `p3-reprocess-without-touch.txt`, `p3-reprocess-leased-rows.txt`, `p5-overload-media-300vu-first-tuning`, `rolling-200vu`, dan `rolling-40vu-after-overload`.
