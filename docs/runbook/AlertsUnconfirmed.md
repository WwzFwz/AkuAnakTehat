# AlertsUnconfirmed

Prioritas P2. Menyala bila ada peringatan yang belum dikonfirmasi perangkat mana pun selama 2 menit.

## Artinya

Notifier mengirim ulang peringatan tanpa tanda terima setiap 3 detik. Bila 2 menit tetap tanpa
tanda terima, berarti tidak ada perangkat yang tersambung, atau tanda terimanya gagal disimpan.
SLO meminta 0 peringatan kritis tanpa tanda terima di akhir game day.

## Periksa

1. Panel "Koneksi CLI". Bila 0, ikuti [NoAlertListener](NoAlertListener.md).
2. Bila ada koneksi, lihat dashboard "Layanan BNPB", pilih `notifier`, lalu kode status rute
   `/v1/alerts/{alert_id}/receipt`:
   - 401: token CLI kedaluwarsa dan CLI gagal meminta token baru. Periksa Auth Service.
   - 503: SQLite Notifier tidak bisa dipakai. Periksa log Notifier.
3. Panel "Belum dikonfirmasi" turun pelan atau diam. Setelah backlog feed, peringatan `regular`
   dikirim paling banyak 20 per putaran, jadi angka yang turun pelan masih wajar.
4. Di perangkat Tim Lapangan, lihat keluaran `field-cli alerts` dan `receipts.jsonl`.

## Selama window pemulihan

Jangan mengubah apa pun di cluster. CLI menyambung ulang dan mengirim tanda terima sendiri. Catat
jam dan angka "Belum dikonfirmasi".

## Setelah window

Daftar peringatan dan tanda terimanya bisa dibaca dari `GET /alerts` Notifier
(`kubectl port-forward svc/notifier 8092`). Peringatan kritis yang tetap tanpa tanda terima di akhir
game day adalah pelanggaran SLO dan wajib masuk post-mortem.

## Selesai bila

"Belum dikonfirmasi" kembali 0.
