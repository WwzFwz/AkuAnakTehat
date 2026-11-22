# Bukti 22 November 2026: uji tambahan dua node

[Indeks bukti](../)

Sesi ini memakai cluster yang sama dengan [14 November](../m2-2026-11-14/README.md), yaitu node-a dan node-c di laptop Dzaky dengan overlay `two-node-ac`. Shard-1 punya salinan di node-a dan node-c, shard-2 hanya di node-c, dan shard-3 hanya di node-a. Kafka berjalan dengan dua broker. Image yang berjalan sama dengan akhir sesi 14 November, yaitu Aggregator `fix-20261114f` dan Client API `fix-20261114d`. Waktu di berkas bukti memakai UTC.

## Ringkasan hasil

| Kriteria | Hasil | File |
| --- | --- | --- |
| P1.4 node hilang | node-c dimatikan pukul 12:46:10 tanpa menghapus datanya. Satu permintaan `/v1/hazards` tepat saat node mati dijawab 503, lalu 22 permintaan berikutnya dijawab 200 dengan `partial: true` dalam paling lama 1,5 detik. Audit API menandai `shard-2`, dan sekitar 89 detik juga `shard-1`, sebagai unit yang tidak terjangkau. Setelah node-c kembali, checksum SATELIT (86.460 data) dan SENSOR_PANTAI (20.668 data) sama persis dengan sebelum node mati, dan jawaban kembali lengkap. BMKG dan PVMBG terus bertambah karena generator mock, jadi checksum keduanya tidak dibandingkan | `p1-node-loss.txt`, `p1-node-loss-events.txt` |
| P2.5 VM dibekukan | node-c dibekukan 15 detik saat memegang leader PVMBG. Setelah bangun, instance itu tidak memanggil PVMBG selama 11 detik sampai Kafka memberinya ulang partisi kontrol, lalu polling lagi. Instance lain tidak mengambil alih selama pembekuan karena broker koordinator ikut beku | `p2-freeze-15s.txt` |
| P2.5 percobaan 30 detik | Pod di node-c diusir Kubernetes setelah node dianggap mati, sehingga leader lama dihapus sebelum terlihat ditolak broker, dan leader pengganti baru aktif sekitar 86 detik setelah panggilan terakhir. Disimpan apa adanya dan tidak dipakai sebagai bukti lulus | `p2-freeze-30s-evicted.txt` |
| P1.7 dan observabilitas | Tangkapan layar dashboard analitik dalam kondisi normal dan saat node-c mati, serta dashboard Game Day di Grafana saat node-c mati | `docs/laporan-m2/assets/figures/19-analitik.png`, `20-analitik-partial.png`, `21-grafana-game-day.png` |

## Kejadian di luar rencana

1. Setelah VM dinyalakan, log pod di node-c tidak bisa dibaca lewat API server karena tunnel agen k3s terputus. Agen k3s di node-c dimulai ulang tanpa mengganggu pod.
2. Setelah dinyalakan kembali, VM node-c macet saat boot dengan layar kosong. VM di-reset sekali dan node kembali Ready sekitar 13 menit setelah dimatikan.
3. fire-processor masih terjebak crash loop seperti pada 14 November, karena state SQLite-nya sudah 1,1 GB.
