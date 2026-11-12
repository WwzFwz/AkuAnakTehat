# Rencana uji dua laptop, versi 2 node

Topologi sekarang dua node: node-a di laptop Dzaky (10.63.44.211) dan node-c di laptop Alfansya (10.63.44.213). Node-b tidak dibuat. Overlay `deploy/overlays/two-node` dipakai untuk deploy.

Uji yang membutuhkan tiga node ditandai **[tunggu 3 node]** dan tidak dijalankan sekarang. Laporan P1 menulis batasan 2 node itu.

Urutan sesi uji cluster tiga node bersama, dari persiapan sampai bukti tersimpan. Laptop 1 adalah ASUS ROG Flow X16 milik Dzaky, yang menjalankan node-a dan k6. Laptop 2 adalah ASUS TUF A14 milik Alfansya, yang menjalankan node-b dan node-c. Semua bukti disimpan di `docs/evidence/m2-<tanggal>/`.

## Sebelum bertemu

| Siapa | Langkah |
| --- | --- |
| Alfansya | Pasang VirtualBox 7.2. Salin ISO `ubuntu-24.04.5-live-server-amd64.iso` dan kunci publik `bnpb_ed25519.pub` dari Dzaky. Tarik `main` terbaru |
| Dzaky | Hapus VM host-only lama (`VBoxManage unregistervm bnpb-node-a --delete`, begitu juga node-b). Bangun arsip image dari `main` terbaru dengan `sh scripts/deploy/build-images.sh save bnpb-images.tar`. Pasang k6 native |
| Keduanya | Matikan Docker Desktop dan tutup aplikasi lain sebelum menyalakan VM. Siapkan hotspot HP dan colok charger |

## 1. Jaringan

1. Sambungkan kedua laptop ke hotspot HP, lalu jalankan `ipconfig` di keduanya untuk melihat subnet.
2. Uji kedua laptop saling menjangkau dengan `ping <alamat-laptop-lain>`. Bila gagal, hotspot memblokir koneksi antarperangkat dan perlu diganti.
3. Pilih tiga alamat di luar rentang DHCP hotspot, misalnya akhiran `.211` sampai `.213`, lalu catat di sini.

## 2. VM dan k3s

| Siapa | Langkah |
| --- | --- |
| Dzaky | `powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso <iso> -Only a -PublicKey <kunci.pub> -Bridge Wi-Fi -Addresses a=10.63.44.211` |
| Alfansya | `powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso <iso> -Only c -PublicKey <kunci.pub> -Bridge Wi-Fi -Addresses c=10.63.44.213` |
| Dzaky | Setelah port 22 node-a menjawab, salin `scripts/cluster` ke node-a lalu `sudo sh install-k3s.sh <alamat-a>`. Simpan token join yang dicetak |
| Alfansya | Di node-c: `sudo sh join-node.sh 10.63.44.211 <token> 10.63.44.213 c` |
| Dzaky | Ambil kubeconfig dari node-a, ganti `127.0.0.1` dengan alamat node-a, lalu pastikan ketiga node Ready dengan `kubectl get nodes -L bnpb.io/node -o wide` |

## 3. Image dan deploy

1. Impor arsip image di setiap node dengan `sudo k3s ctr images import bnpb-images.tar`.
2. Deploy dengan `sh scripts/deploy/deploy.sh two-node`, lalu tunggu semua pod Running dengan `kubectl -n sistem-informasi-kebencanaan-bnpb get pods -o wide`.
3. Muat katalog dengan `sh scripts/deploy/load-catalog.sh <katalog.csv> -format csv` atau katalog sintetis `sh scripts/deploy/load-catalog.sh -count 30000 -seed 42`.
4. Buka dashboard analitik di port 30400 dan Grafana di port 30300 node-a.
5. Simpan `kubectl get nodes,pods -o wide` sebagai `cluster-state.txt`.

## 4. Uji per kriteria

Jalankan berurutan, karena beberapa uji meninggalkan keadaan yang dipakai uji berikutnya. Setelah setiap uji yang mengubah keadaan, jalankan `sh scripts/gameday/reset.sh`.

| Urutan | Kriteria | Perintah utama | Simpan sebagai |
| --- | --- | --- | --- |
| 1 | P1.1, P1.2 sebaran | `py scripts/gameday/report_distribution.py --output <bukti>/distribution.json` sebelum dan sesudah lonjakan `load-catalog.sh -count 5000 -spike-region "<wilayah>"`, ditambah tangkapan layar Grafana beban node | `distribution*.json`, gambar |
| 2 | P1.3 baca lintas shard | Perintah P1 di README, termasuk satu shard dimatikan untuk `partial` | `p1-read.txt` |
| 3 | P2.1 sampai P2.3 leader | `kubectl logs -l app.kubernetes.io/name=aggregator --prefix \| grep poll_leader_acquired`, lalu hapus pod leader | `p2-leader.txt` |
| 4 | [tunggu 3 node] P2.4 jam bergeser pada node lain | Perintah P2.4 di README pada node-b | `p2-clock.txt` |
| 5 | [tunggu 3 node] P2.5 VM dibekukan | `sh scripts/gameday/freeze-node.sh bnpb-node-b 30` di laptop 2 saat node-b memegang leader | `p2-freeze.txt` |
| 6 | P3 semua kriteria | Perintah P3 di README, dengan laporan dari `field-cli report` saat Aggregator di-scale ke 0 | `p3-*.txt` |
| 7 | P5.1 jalur kritis | `field-cli alerts --device-id cli-1 --receipts-file receipts.jsonl` selama uji sensor, lalu `py scripts/gameday/reconcile_alerts.py --receipts receipts.jsonl --output <bukti>/alerts.json` | `alerts.json` |
| 8 | [tunggu 3 node] P1.4 node dihapus | Di laptop 2: `VBoxManage controlvm bnpb-node-c poweroff` lalu `VBoxManage unregistervm bnpb-node-c --delete`. Bandingkan checksum Audit API sebelum dan sesudah | `p1-node-loss.txt` |
| 9 | [tunggu 3 node] P1.5, P1.6 node baru | `kubectl delete node node-c`, buat ulang node-c, `join-node.sh ... c`, lalu `sh scripts/cluster/replace-node.sh c c`. Ulangi uji 8 pada node-b | `p1-replace.txt` |
| 10 | P2.6 sampai P2.8 load test | Di laptop 1: `py scripts/loadtest/scale_during_load.py`, `throughput_ratio.py`, dan `rolling_update.py` sesuai README | folder `load`, `scale`, `throughput`, `rolling` |
| 11 | Bonus autoscaling | Pantau `kubectl get hpa client-api -w` selama uji 10 | `hpa.txt`, gambar |
| 12 | Bonus jaringan (Wi-Fi laptop Alfansya dimatikan, memutus node-c saja) | Ukur `ping` antar-node, lalu matikan Wi-Fi laptop 2 sekitar 2 menit dan nyalakan lagi. Catat jawaban `partial`, 503 laporan lapangan, dan pemulihan | `bonus-network.txt` |
| 13 | Tester Agent | `sh scripts/gameday/practice.sh <skenario> <bukti>/practice` untuk keenam skenario | folder `practice` |

## 5. Penutup sesi

1. Jalankan `sh scripts/gameday/reset.sh`.
2. Commit folder bukti, lalu isi kolom bukti di laporan dan hapus kotak `\pending` yang sudah terjawab.
3. Simpan VM dengan `VBoxManage controlvm <vm> savestate` di masing-masing laptop bila sesi dilanjutkan nanti.
