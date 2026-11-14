# Rencana uji tiga node

Rencana sesi berikutnya, saat ketiga node berjalan bersama. Uji yang tidak membutuhkan tiga node sudah dijalankan pada [14 November](../../docs/evidence/m2-2026-11-14/README.md) di node-a dan node-c, jadi sesi ini hanya menjalankan sisanya. Semua bukti disimpan di `docs/evidence/m2-<tanggal>/`.

## Topologi

| Node | Laptop | Alamat cluster | Keterangan |
| --- | --- | --- | --- |
| node-a | Dzaky (ASUS ROG Flow X16) | 192.168.77.11 | Control plane, juga menjalankan k6 |
| node-c | Dzaky | 192.168.77.13 | |
| node-b | Alfansya (ASUS TUF A14) | 192.168.77.12 | Satu-satunya node di host lain |

Ketiga VM memakai adaptor *bridged* ke Wi-Fi dengan subnet privat 192.168.77.0/24. Subnet ini tidak pernah dibagikan DHCP jaringan mana pun, sehingga alamat node tidak bentrok dengan perangkat lain. Laptop Dzaky menjangkau cluster lewat *port forwarding* NAT VirtualBox di 127.0.0.1: SSH node-a di 22011, SSH node-c di 22013, API k3s di 6443, dan NodePort 30080, 30300, 30400, serta 30686. node-b dijangkau lewat node-a dengan `ssh -F C:/Users/ASUS/VMs/ssh_config node-b`.

Letak shard `1=a,b 2=b,c 3=c,a` membuat setiap node memegang dua dari tiga shard. Kehilangan node-b masih menyisakan satu salinan setiap shard.

## 1. Jaringan

Sesi 14 November menunjukkan bahwa laptop yang saling menjawab `ping` belum tentu bisa mengalirkan data. Di eduroam, ping antar-laptop 10 sampai 30 ms, tetapi aliran data hanya sekitar 50 KB/s, terlalu lambat untuk replikasi Kafka dan PostgreSQL. Hotspot HP Alfansya memblokir koneksi antarperangkat.

1. Sambungkan kedua laptop ke jaringan yang sama, utamakan hotspot HP Dzaky atau kabel LAN.
2. Nyalakan ketiga VM, lalu pastikan node-a menjangkau node-b dengan `ping -c 5 192.168.77.12` dari node-a.
3. Ukur aliran data dari node-a ke node-b: di node-b jalankan `nc -l 5001 | wc -c`, lalu di node-a `head -c 8000000 /dev/zero | nc -N 192.168.77.12 5001` sambil mengukur waktunya. Lanjutkan hanya bila lebih cepat dari 1 MB/s.

## 2. Cluster

| Siapa | Langkah |
| --- | --- |
| Alfansya | Nyalakan VM node-b. Alamatnya sudah 192.168.77.12 dan agen k3s mendaftar ulang sendiri |
| Dzaky | Pastikan ketiga node Ready dengan `kubectl get nodes -L bnpb.io/node -o wide` |
| Dzaky | Bangun arsip image dari `main` terbaru dengan `sh scripts/deploy/build-images.sh save bnpb-images.tar`, lalu impor di setiap node dengan `sudo k3s ctr images import bnpb-images.tar` |
| Dzaky | Pastikan `iptables` node-b menunjuk ke `iptables-nft` secara relatif (`ls -l /usr/sbin/iptables`). Bila belum, jalankan `sudo ln -sfn iptables-nft /usr/sbin/iptables` supaya skenario `partition` Tester Agent bisa berjalan |
| Dzaky | Deploy dengan `sh scripts/deploy/deploy.sh demo`, lalu simpan `kubectl get nodes,pods -o wide` sebagai `cluster-state.txt` |

Bila deploy gagal di Aggregator karena `ANALYTICS_KEY` atau `AUDIT_TOKEN` kosong, lengkapi env lokal dengan `sh scripts/secrets/generate.sh -upgrade` lalu ulangi deploy.

## 3. Uji yang tersisa

Jalankan berurutan. Setelah setiap uji yang mengubah keadaan, tunggu semua pod Ready sebelum uji berikutnya.

| Urutan | Kriteria | Perintah utama | Simpan sebagai |
| --- | --- | --- | --- |
| 1 | P2.1 tiga instance di tiga node | `kubectl -n $NS get pods -l app.kubernetes.io/name=aggregator -o wide` | `p2-placement.txt` |
| 2 | Bonus node di host berbeda | `ssh -F C:/Users/ASUS/VMs/ssh_config node-a ping -c 20 192.168.77.12`, lalu matikan Wi-Fi laptop Alfansya sekitar 2 menit dan nyalakan lagi. Catat jawaban `partial`, laporan lapangan, dan waktu pulih | `bonus-network.txt` |
| 3 | P2.4 jam bergeser | Perintah P2.4 di README pada node-b, atau skenario `clock-skew` Tester Agent | `p2-clock.txt` |
| 4 | P2.5 VM dibekukan | `sh scripts/gameday/freeze-node.sh bnpb-node-b 30` di laptop Alfansya saat node-b memegang leader | `p2-freeze.txt` |
| 5 | P1.4 node dihapus | Di laptop Alfansya: `VBoxManage controlvm bnpb-node-b poweroff` lalu `VBoxManage unregistervm bnpb-node-b --delete`. Bandingkan checksum Audit API sebelum dan sesudah | `p1-node-loss.txt` |
| 6 | P1.5, P1.6 node baru | `kubectl delete node node-b`, buat ulang node-b dengan `create-vms.ps1 -Only b`, `join-node.sh ... b`, lalu `sh scripts/cluster/replace-node.sh b b`. Ulangi urutan 5 pada node-c | `p1-replace.txt` |
| 7 | P2.6 sampai P2.8 load test | Di laptop Dzaky: `py scripts/loadtest/scale_during_load.py`, `throughput_ratio.py`, dan `rolling_update.py` sesuai README. Catat jumlah VU yang dipakai | folder `load`, `scale`, `throughput`, `rolling` |
| 8 | Tester Agent `wipe-node` | `sh scripts/gameday/practice.sh wipe-node <bukti>/practice` | folder `practice` |

## Catatan untuk Windows dan perangkat ini

- Git Bash mengubah argumen yang diawali `/` menjadi path Windows. Jalankan `kubectl exec ... /app` dan `practice.sh` dengan `MSYS_NO_PATHCONV=1`.
- `practice.sh` hanya mengirim permintaan ke Tester Agent. Hasilnya muncul di log agen beberapa detik sampai menit kemudian, jadi ambil log dan periksa pemulihan sistem setelah skenario selesai.
- Dua VM di laptop Dzaky berjalan di atas Hyper-V, dan node-c sempat NotReady berkali-kali karena *RCU stall* saat beban tinggi. Tutup aplikasi lain dan pantau `kubectl get nodes` selama load test. Hasil yang diambil saat node NotReady tidak dipakai sebagai bukti lulus.
- Bila `kubectl exec` atau `kubectl logs` ke node-c menjawab 502 padahal node Ready, restart agen dengan `sudo systemctl restart k3s-agent` di node itu. Container tetap berjalan.
- Kapasitas cluster dua laptop sekitar 80 permintaan per detik. Uji 10.000 VU di P2.6 hampir pasti tidak muat, jadi catat jumlah VU tertinggi yang lulus beserta batasannya.

## Penutup sesi

1. Kembalikan PVMBG Mock ke keadaan normal dan Aggregator ke tiga replika seperti di bagian pemulihan README.
2. Commit folder bukti, lalu isi kolom bukti di laporan dan hapus kotak `\pending` yang sudah terjawab.
3. Simpan VM dengan `VBoxManage controlvm <vm> savestate` di masing-masing laptop bila sesi dilanjutkan nanti.
