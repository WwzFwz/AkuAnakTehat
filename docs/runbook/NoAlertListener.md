# NoAlertListener

Prioritas P2. Menyala bila tidak ada CLI Tim Lapangan yang tersambung ke aliran peringatan selama
2 menit, atau metrik Notifier tidak terbaca sama sekali.

## Artinya

Peringatan tidak hilang. Notifier menyimpannya dan mengirimnya begitu ada perangkat yang
tersambung, tetapi waktunya tetap dihitung dari `received_at`, jadi latensi bertambah.

## Periksa

1. Panel "Koneksi CLI" di dashboard Game Day.
2. Pod Notifier dan Traefik hidup:

   ```sh
   kubectl get pods -l app.kubernetes.io/name=notifier -o wide
   kubectl get pods -l app.kubernetes.io/name=traefik -o wide
   ```

3. Bila Notifier tidak terbaca Prometheus, ikuti juga [ScrapeTargetDown](ScrapeTargetDown.md).
4. Di perangkat Tim Lapangan, keluaran `field-cli alerts`. Pesan 503 `alerts_disabled` berarti
   Notifier berjalan tanpa kunci publik JWT, yaitu Secret `jwt-keys` tidak terpasang.

## Selama window pemulihan

Jangan mengubah apa pun di cluster. CLI menyambung ulang sendiri dengan jeda yang makin panjang.
Catat jam koneksi putus dan tersambung kembali.

## Setelah window

Bila CLI tidak pernah tersambung lagi padahal Notifier hidup, simpan log CLI dan log Notifier untuk
post-mortem.

## Selesai bila

"Koneksi CLI" paling sedikit 1 dan "Belum dikonfirmasi" mulai turun.
