# Bukti 7 November 2026: cluster dua node pertama

[Indeks bukti](../)

Percobaan pertama manifest M2 pada k3s sungguhan. Topologinya **belum topologi demo**: hanya node-a dan node-b, sedangkan node-c belum ada. Karena itu Kafka dijalankan dengan dua broker dan replication factor 2, shard 2 dan shard 3 masing-masing punya satu salinan, dan overlay sementara `two-node` tidak masuk repository. Hasil di sini dipakai untuk menemukan bug dan mengukur memori, bukan untuk menilai P1.4 sampai P1.6.

## Lingkungan

| Node | VM | Alamat | RAM VM | vCPU | Host |
| --- | --- | --- | --- | --- | --- |
| node-a | `bnpb-node-a` | 192.168.56.11 | 5 GiB | 4 | Laptop Dzaky, RAM 16 GB (15,3 GB terpakai Windows) |
| node-b | `bnpb-node-b` | 192.168.56.12 | 3,5 GiB | 3 | Laptop yang sama |

VirtualBox 7.2.2 berjalan di atas Hyper-V (mode NEM), karena VBS dan Windows Hello Enhanced Sign-in Security menyalakan hypervisor walaupun `hypervisorlaunchtype` dimatikan. k3s v1.31.6+k3s1, Ubuntu 24.04.5.

## Hasil

| Pemeriksaan | Hasil | File |
| --- | --- | --- |
| `sh scripts/deploy/deploy.sh` satu perintah | Selesai dengan exit 0, termasuk Tester Agent | `cluster-state.txt` |
| Data mengalir dari mock ke tiga shard | 22, 28, dan 27 HazardEvent di shard 1, 2, dan 3 beberapa menit setelah deploy | |
| Jalur publik lewat Traefik di kedua node | Token `bnpb-ops`, lalu `GET /v1/hazards` menjawab 200 lewat 192.168.56.11 dan 192.168.56.12 | |
| Rolling update tanpa `preStop` | 7.326 request, 68 gagal (28 jawaban 502, sisanya timeout dan koneksi gagal) | `rolling-update-before-prestop.txt` |
| Rolling update Client API dan Aggregator lalu `kubectl rollout undo`, dengan `preStop` | 10.736 request, tidak ada yang gagal selama rollout. 98 jawaban 401 muncul 90 detik setelah rollout selesai karena token uji kedaluwarsa (TTL 60 detik ditambah toleransi 60 detik) | `rolling-update-after-prestop.txt` |

## Memori

Pemakaian nyata dengan seluruh stack berjalan di dua node: node-a 1,7 GB dan node-b 1,2 GB, dengan Kafka sekitar 400 MiB per broker dan PostgreSQL 90 sampai 130 MiB per salinan. Request Lampiran B memakai 70% kapasitas node-a dan 69% kapasitas node-b.

Di sisi host, kedua VM memakai 7,3 GB, dan RAM yang tersisa untuk Windows tinggal 0,2 sampai 1,3 GB. Pada keadaan itu Windows menukar memori VM ke disk, dan node-b berhenti sekitar 140 detik (`soft lockup - CPU#2 stuck for 140s`, lihat `node-b-soft-lockup.txt`). k3s menandai node-b NotReady dan permintaan lewat node-b timeout (`node-b-stall-during-test.txt`). Kegagalan ini berasal dari host, bukan dari sistem, dan menjadi dasar keputusan perangkat demo: tiga VM tidak muat di satu laptop ini.

## Bug yang ditemukan dan diperbaiki

| Bug | Perbaikan | Commit |
| --- | --- | --- |
| Autoinstall VirtualBox tidak memasang SSH server dan perintah pasca-instalasi menulis ke path di luar chroot | `create-vms.ps1` memasang `openssh-server`, menulis netplan dari dalam chroot, mematikan DHCP host-only, dan bisa memasang kunci host | `128162a` |
| Tiga consumer gagal membuka SQLite karena folder `hostPath` milik root | Init container memberikan `/data` ke user layanan | `128162a` |
| Traefik tidak membuat rute sama sekali karena tidak boleh membaca `nodes` | ClusterRole Traefik ditambah izin `nodes` | `128162a` |
| Rolling update menghasilkan 502 karena Client API berhenti sebelum endpoint-nya dilepas | `preStop` 5 detik pada Client API dan Auth Service | `7e11a20` |
