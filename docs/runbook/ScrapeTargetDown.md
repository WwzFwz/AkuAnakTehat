# ScrapeTargetDown

Prioritas P3. Menyala bila Prometheus tidak bisa membaca `/metrics` sebuah pod aplikasi selama
2 menit.

## Artinya

Pod masih terdaftar `Running`, tetapi tidak menjawab. Biasanya node pod itu mati dan Kubernetes
belum memindahkan pod-nya, atau prosesnya macet. Panel pod itu kosong, dan alert lain yang memakai
metriknya bisa ikut diam. Misalnya Notifier yang tidak terbaca membuat
[AlertsUnconfirmed](AlertsUnconfirmed.md) tidak bisa menyala.

## Periksa

1. Halaman `/targets` Prometheus (`kubectl port-forward svc/prometheus 9090`) menunjukkan pod dan
   galatnya.
2. Node dan pod:

   ```sh
   kubectl get nodes
   kubectl get pods -o wide | grep <pod>
   ```

   - Node `NotReady`: wajar saat skenario mematikan node. Pod dipindah setelah node ditandai mati.
   - Node sehat dan pod `Ready`, tetapi tetap tidak terbaca: periksa anotasi `prometheus.io/port`
     pod itu dan NetworkPolicy `prometheus-scrapes-everything`.

## Selama window pemulihan

Jangan mengubah apa pun. Catat pod, node, dan jam mulai.

## Setelah window

Bila penyebabnya anotasi atau NetworkPolicy, tulis perbaikannya sebagai usulan untuk pemilik
manifest itu.

## Selesai bila

Target kembali `UP` di `/targets`.
