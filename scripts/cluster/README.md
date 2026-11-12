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

node-a berjalan di laptop pertama (RAM 15,3 GiB, 16 thread), sedangkan node-b dan node-c di laptop kedua (RAM 16 GB). Laptop pertama hanya menampung satu VM, karena dengan dua VM RAM host tersisa sekitar 1 GB dan node-b sempat membeku. Sisa RAM laptop pertama dipakai k6 saat load test. Kafka, Aggregator, Client API, dan Traefik tersebar di ketiga node.

## Langkah dari awal

1. Bila Windows mengizinkan, matikan Hyper-V supaya VirtualBox berjalan dengan VT-x langsung. Jalankan dari PowerShell Administrator, lalu reboot. Docker Desktop dan WSL2 tidak bisa dipakai selama Hyper-V mati.

   ```powershell
   bcdedit /set hypervisorlaunchtype off
   ```

   Pada laptop pertama, langkah ini dan mematikan Memory Integrity tidak cukup, karena Virtualization-based Security dan Windows Hello Enhanced Sign-in Security tetap menyalakan hypervisor. VirtualBox lalu berjalan di atas Hyper-V (mode NEM, tertulis `NEM:` di `VBox.log`). Cluster tetap berjalan tetapi lebih lambat, dan memori VM ikut ditukar ke disk bila host kehabisan RAM. Sisakan minimal 3 GB RAM bebas di host.

2. Buat VM beserta kunci SSH host. Login VM dibuat sekali dan disimpan di `env/vm.env`, yang diabaikan Git. Instalasi berjalan tanpa layar dan butuh 15 sampai 30 menit per VM. `-Only` membatasi node yang dibuat, sehingga host dengan RAM terbatas bisa memasangnya satu per satu.

   ```powershell
   ssh-keygen -t ed25519 -f C:\Users\ASUS\VMs\bnpb_ed25519
   powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso C:\Users\ASUS\VMs\iso\ubuntu-24.04.5-live-server-amd64.iso -Only a,b -PublicKey C:\Users\ASUS\VMs\bnpb_ed25519.pub
   ```

   Autoinstall bawaan VirtualBox tidak memasang SSH server. Karena itu skrip memasang `openssh-server`, menulis alamat host-only dari dalam chroot installer, mematikan DHCP pada adaptor itu, dan memberi user `bnpb` sudo tanpa password. Node siap ketika port 22 di alamatnya menjawab. Laptop yang tidur ikut membekukan VM, jadi biarkan host menyala dan lid terbuka selama instalasi.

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

## Node di dua laptop

Alamat host-only `192.168.56.0/24` hanya berlaku di dalam satu laptop. Karena node-b dan node-c berjalan di laptop kedua, adaptor cluster semua VM dijembatani (*bridged*) ke satu jaringan yang diikuti kedua laptop. Hotspot HP paling aman, karena Wi-Fi kampus sering memblokir koneksi antarperangkat.

1. Sambungkan kedua laptop ke hotspot. Jalankan `ipconfig` untuk melihat subnetnya, lalu pilih tiga alamat di luar rentang yang dibagikan hotspot lewat DHCP, misalnya `.211` sampai `.213`.

2. Buat VM di masing-masing laptop dengan `-Bridge` dan `-Addresses`. `-Bridge` menerima nama koneksi Windows seperti `Wi-Fi` atau nama perangkat dari `VBoxManage list bridgedifs`.

   ```powershell
   # Laptop pertama
   powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso <iso> -Only a -PublicKey <kunci.pub> -Bridge Wi-Fi -Addresses a=192.168.43.211
   # Laptop kedua
   powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso <iso> -Only b,c -PublicKey <kunci.pub> -Bridge Wi-Fi -Addresses b=192.168.43.212,c=192.168.43.213
   ```

3. Lanjutkan langkah 3 sampai 7 dengan alamat baru, misalnya `sudo sh install-k3s.sh 192.168.43.211` dan `sudo sh join-node.sh 192.168.43.211 <token> 192.168.43.213 c`.

Adaptor pertama tetap NAT, jadi VM tetap mendapat internet walaupun hotspot tidak membagikan alamat kepadanya. VM yang sudah dibuat dengan host-only perlu dibuat ulang (`VBoxManage unregistervm bnpb-node-a --delete`), karena alamat node menjadi identitasnya di k3s. Bila subnet hotspot berubah, misalnya karena ganti HP, VM juga perlu dibuat ulang.

## Mengganti node

Bila node-b hilang dan node pengganti sudah bergabung dengan huruf `d`, jalankan:

```bash
sh scripts/cluster/replace-node.sh b d
```

Skrip memperbarui penempatan shard, menghapus claim yang menunjuk disk node lama, lalu menunggu Patroni menyalin shard dan broker baru bergabung. Penulisan dan pembacaan tetap berjalan, karena setiap shard masih punya salinan lain dan Kafka masih punya dua broker. Node yang sama dengan disk kosong cukup bergabung ulang dengan hurufnya sendiri setelah objek Node lamanya dihapus.

## Hasil percobaan

Langkah 1 sampai 7 sudah dijalankan pada node-a dan node-b di satu laptop pada 7 November 2026, dengan overlay sementara dua node. Hasil dan bug yang ditemukan ada di [docs/evidence/m2-2026-11-07](../../docs/evidence/m2-2026-11-07/README.md).

Yang belum diuji karena node ketiga belum bergabung: penggantian node dengan `replace-node.sh`, Patroni mengisi ulang replica pada disk kosong, Kafka KRaft pulih dari disk kosong, dan k3s menerima kembali node yang datanya terhapus. Mode `-Bridge` untuk node di dua laptop sudah tersedia, tetapi belum dicoba pada hotspot sungguhan.
