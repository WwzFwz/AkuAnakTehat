# UnprocessedMessagesRetrying

Prioritas P2. Menyala bila ada pesan `retrying` dari sebuah sumber selama 10 menit.

## Artinya

Pesan `retrying` dicoba lagi otomatis dengan jeda mulai 5 detik sampai paling lama 5 menit. Setelah
10 menit, penyebabnya belum hilang. Pesan yang gagal 20 kali pindah ke `parked`.

## Periksa

```sh
curl -H "Authorization: Bearer $OPS_TOKEN" \
  "$API/v1/ops/unprocessed?status=retrying&limit=50"
```

Lihat kolom `reason`:

- `storage_unavailable`: shard tujuan tidak terjangkau. Ikuti [ShardUnavailable](ShardUnavailable.md).
- `held_behind: <message_id>`: pesan ini menunggu pesan lain dengan `source_ref_id` yang sama.
  Pesan penahannya biasanya `parked`, jadi ikuti
  [UnprocessedMessagesParked](UnprocessedMessagesParked.md). Begitu penahannya pulih, pesan ini
  ikut dilepas.

## Selama window pemulihan

Jangan memproses ulang. Catat alasan, jumlah, dan jam mulai.

## Setelah window

Setelah penyebabnya hilang, pesan pulih sendiri pada percobaan berikutnya. Bila tidak sabar menunggu
jeda 5 menit, proses ulang lewat `POST /v1/ops/unprocessed/reprocess` seperti di
[UnprocessedMessagesParked](UnprocessedMessagesParked.md).

## Selesai bila

Tidak ada lagi pesan `retrying` untuk sumber itu.
