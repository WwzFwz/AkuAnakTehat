# CriticalAlertsSlow

Prioritas P1. Menyala bila p95 pengiriman peringatan kritis dalam 5 menit terakhir di atas 5 detik
selama 2 menit.

## Artinya

Bukan satu atau dua peringatan yang lambat, tetapi sebagian besar peringatan kritis sedang lambat.
Kriteria P5.1 meminta p95 paling lama 5 detik.

## Periksa

1. Panel "Latensi peringatan kritis" dan "Koneksi CLI" di dashboard Game Day.
2. Pod Notifier dan broker Kafka:

   ```sh
   kubectl get pods -l app.kubernetes.io/name=notifier -o wide
   kubectl get pods -l app.kubernetes.io/name=kafka -o wide
   ```

3. Dashboard "Layanan BNPB", pilih `notifier`: CPU dan memori dekat batas, atau dependensi `kafka`
   gagal.
4. Trace di Jaeger seperti di [CriticalAlertBudgetBurning](CriticalAlertBudgetBurning.md).

Penyebab yang paling mungkin:

- Pod Notifier pindah node. Koneksi SSE putus, CLI menyambung ulang, dan peringatan menunggu.
- Dua broker hilang, sehingga produce dengan `min.insync.replicas=2` gagal sampai broker kembali.
- Node Notifier atau node CLI kehilangan jaringan.

## Selama window pemulihan

Jangan mengubah apa pun. Catat jam mulai, pod dan node yang terlibat, dan simpan log Notifier:

```sh
kubectl logs -l app.kubernetes.io/name=notifier --since=15m > notifier.log
```

## Setelah window

Cocokkan jam lonjakan dengan kejadian di cluster (node mati, broker mulai ulang). Tulis post-mortem.

## Selesai bila

p95 kembali di bawah 5 detik dan alert padam.
