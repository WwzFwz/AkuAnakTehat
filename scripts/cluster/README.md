# cluster

[Peta repository](../../README.md)

Skrip untuk membangun cluster demo: tiga VM VirtualBox dengan kernel terpisah, k3s, dan penggantian node untuk P1.5 dan P1.6.

| File | Dijalankan di | Isi |
| --- | --- | --- |
| `create-vms.ps1` | Windows | Membuat `bnpb-node-a`, `-b`, dan `-c` dengan instalasi Ubuntu otomatis |
| `install-k3s.sh` | node-a | Control plane dan worker, Traefik bawaan dimatikan, deteksi node mati dipercepat |
| `join-node.sh` | node-b, node-c, node pengganti | Worker dengan label `bnpb.io/node` |
| `render-shards.py` | Host | Menulis manifest shard dari penempatan di `deploy/base/stores/postgres/placement.txt` |
| `replace-node.sh` | Host dengan kubectl | Memindahkan salinan shard dan broker dari node yang hilang ke node baru |

## Topologi

| Node | VM | Alamat host-only | RAM | CPU | Isi tetap |
| --- | --- | --- | --- | --- | --- |
| node-a | `bnpb-node-a` | 192.168.56.11 | 5 GiB | 4 | Control plane, Redis, Auth Service, Notifier, mock, shard 1 dan 3 |
| node-b | `bnpb-node-b` | 192.168.56.12 | 3,5 GiB | 3 | Shard 1 dan 2 |
| node-c | `bnpb-node-c` | 192.168.56.13 | 3,5 GiB | 3 | Shard 2 dan 3 |

Ketiganya berjalan di satu laptop dengan RAM 15,3 GiB dan 16 thread. Kafka, Aggregator, Client API, dan Traefik tersebar di ketiga node.

## Langkah dari awal

1. Matikan Hyper-V supaya VirtualBox berjalan dengan VT-x langsung. Jalankan dari PowerShell Administrator, lalu reboot. Docker Desktop dan WSL2 tidak bisa dipakai selama Hyper-V mati.

   ```powershell
   bcdedit /set hypervisorlaunchtype off
   ```

2. Buat ketiga VM. Login VM dibuat sekali dan disimpan di `env/vm.env`, yang diabaikan Git. Instalasi berjalan tanpa layar dan butuh sekitar 15 sampai 30 menit per VM.

   ```powershell
   powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso C:\Users\ASUS\VMs\iso\ubuntu-24.04.5-live-server-amd64.iso
   ```

3. Salin folder `scripts/cluster` ke node-a, lalu pasang control plane.

   ```bash
   sudo sh install-k3s.sh 192.168.56.11
   ```

4. Gabungkan node-b dan node-c dengan token yang dicetak langkah 3.

   ```bash
   sudo sh join-node.sh 192.168.56.11 <token> 192.168.56.12 b
   ```

5. Salin `/etc/rancher/k3s/k3s.yaml` dari node-a ke host, ganti `127.0.0.1` dengan `192.168.56.11`, lalu pakai sebagai `KUBECONFIG`. Pastikan ketiga node `Ready` dengan `kubectl get nodes -L bnpb.io/node`.

6. Bangun image dan impor ke setiap node, atau push ke GHCR. Lihat `scripts/deploy/build-images.sh`.

7. Deploy semuanya dengan satu perintah dari root repository.

   ```bash
   sh scripts/deploy/deploy.sh demo
   ```

## Mengganti node

Bila node-b hilang dan node pengganti sudah bergabung dengan huruf `d`, jalankan:

```bash
sh scripts/cluster/replace-node.sh b d
```

Skrip memperbarui penempatan shard, menghapus claim yang menunjuk disk node lama, lalu menunggu Patroni menyalin shard dan broker baru bergabung. Penulisan dan pembacaan tetap berjalan, karena setiap shard masih punya salinan lain dan Kafka masih punya dua broker. Node yang sama dengan disk kosong cukup bergabung ulang dengan hurufnya sendiri setelah objek Node lamanya dihapus.

## Yang belum diuji

Skrip-skrip ini belum pernah dijalankan pada VM nyata. Perilaku yang perlu dibuktikan pada percobaan pertama tercatat di rancangan, bagian yang belum pasti: Patroni mengisi ulang replica pada disk kosong, Kafka KRaft pulih dari disk kosong, dan k3s menerima kembali node yang datanya terhapus.
