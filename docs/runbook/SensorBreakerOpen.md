# SensorBreakerOpen

Prioritas P2. Menyala bila circuit breaker sensor-adapter terbuka selama 2 menit.

## Artinya

Breaker terbuka setelah 3 kegagalan beruntun (`SENSOR_BREAKER_FAILURES`). Jedanya mulai 5 detik dan
berlipat dua setiap probe gagal sampai 60 detik, dengan jitter. Saat setengah terbuka hanya satu
probe yang lewat. Terbuka 2 menit berarti beberapa probe sudah gagal dan Sensor Pantai masih
bermasalah.

Data pesisir menjadi basi. Klien dijawab cepat dengan data terakhir dan `stale_since` di `sources`,
bukan menunggu timeout (P5.4). Sumber lain tidak terdampak (P5.3).

## Periksa

1. Panel "Breaker Sensor Pantai" dan "Umur data sensor" di dashboard Game Day.
2. Permintaan ke sensor tidak melonjak, di Prometheus:

   ```promql
   sum by (outcome) (rate(bnpb_sensor_requests_total[1m]))
   ```

   `short_circuited` mendominasi, sedangkan `ok` ditambah `error` tetap rendah.
3. Jenis kerusakan sensor: `sum by (reason) (increase(bnpb_sensor_violations_total[5m]))`.
4. Sumber lain tetap cepat: dashboard "Layanan BNPB", p95 `client-api` dan dependensi `bmkg`.

## Selama window pemulihan

Jangan mengubah apa pun. Breaker menutup sendiri saat probe berhasil. Catat jam terbuka, jam
tertutup, dan laju permintaan ke sensor. Ini bukti P5.4.

## Setelah window

Bila sensor sudah sehat tetapi breaker tetap terbuka lebih dari 2 menit, simpan log sensor-adapter
untuk post-mortem.

## Selesai bila

Breaker tertutup dan "Umur data sensor" kembali di bawah `SENSOR_STALE_AFTER` (90 detik).
