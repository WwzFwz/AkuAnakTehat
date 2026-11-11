# CriticalAlertBudgetBurning

Prioritas P1. Menyala bila lebih dari 1% peringatan kritis dalam 30 menit terakhir mendapat tanda
terima pertama lebih dari 5 detik setelah `received_at`.

## Artinya

SLO jalur peringatan di `docs/api/alerts.md` mengizinkan 1% peringatan kritis terlambat. Alert ini
berarti jatah itu sudah habis untuk 30 menit terakhir. Peringatannya tetap sampai, tetapi terlambat.

## Periksa

1. Baris "SLO jalur peringatan kritis" di dashboard Game Day. Catat nilai "Tiba dalam 5 detik",
   "Sisa error budget", dan jam angkanya mulai turun.
2. Panel "Latensi peringatan kritis". Lonjakan p99 sesaat biasanya bertepatan dengan node mati atau
   broker berganti leader. Bila p95 juga di atas 5 detik, ikuti
   [CriticalAlertsSlow](CriticalAlertsSlow.md).
3. Panel "Koneksi CLI". Bila sempat 0, peringatan menunggu CLI tersambung lagi. Ikuti
   [NoAlertListener](NoAlertListener.md).
4. Di Jaeger, buka trace `kafka.produce bnpb.coastal.critical.v1` dari `sensor-adapter` pada jam
   yang sama, lalu lihat langkah mana yang lama sampai span `kafka.consume` di `notifier`.

## Selama window pemulihan

Jangan mengubah apa pun. Catat jam, nilai budget, dan `alert_id` peringatan yang terlambat dari
`receipts.jsonl` milik field-cli.

## Setelah window

Bandingkan event kritis dengan tanda terima lewat `GET /alerts` Notifier
(`kubectl port-forward svc/notifier 8092`) dan `receipts.jsonl`. Angka pemakaian budget masuk
laporan P5.8. Tulis post-mortem.

## Selesai bila

Rasio 30 menit kembali di atas 99%. Alert ini tidak memakai `for`, jadi baru padam setelah
peringatan yang terlambat keluar dari jendela 30 menit.
