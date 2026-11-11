# UnprocessedMessagesParked

Prioritas P3. Menyala bila ada pesan `parked` dari sebuah sumber selama 5 menit.

## Artinya

Pesan `parked` tidak akan berhasil tanpa perubahan sistem, misalnya skema PVMBG berubah atau data
Sensor Pantai melanggar kontrak. Menyisihkan pesan seperti ini adalah perilaku yang diminta (P3.2,
P5.2), jadi alert ini bukan tanda sistem rusak. Alert tetap menyala selama pesan itu ada.

## Periksa

Daftar pesan dibaca lewat Client API dengan token klien `bnpb-ops`. Cara mengisi `$API` dan
`$OPS_TOKEN` ada di [README](README.md).

```sh
curl -H "Authorization: Bearer $OPS_TOKEN" \
  "$API/v1/ops/unprocessed?status=parked&source=PVMBG&limit=50"
```

Kolom `reason` menjelaskan penyebabnya. Payload asli bisa dibaca di
`/v1/ops/unprocessed/{message_id}/payload`. Semua alasan ada di `docs/api/ops.md`.

## Selama window pemulihan

Jangan memproses ulang atau mengubah ConfigMap. Catat alasan dan jumlah pesan.

## Setelah window

- `schema_incompatible`: tinjau perubahan skema bersama tim. Bila diterima, tambahkan aturannya di
  `SCHEMA_ADAPTATIONS` pada ConfigMap `aggregator-config`, rollout ulang Aggregator, lalu proses
  ulang dengan token yang punya scope `ops:failed:write`:

  ```sh
  curl -X POST -H "Authorization: Bearer $OPS_TOKEN" -H "Content-Type: application/json" \
    -d '{"source":"PVMBG"}' "$API/v1/ops/unprocessed/reprocess"
  ```

  Ulangi sampai `remaining` bernilai 0.
- `contract_violation` dari Sensor Pantai, `invalid_value`, `malformed`, dan sejenisnya: data itu
  memang ditolak. Jangan diproses ulang. Catat di post-mortem sebagai bukti P5.2.

## Selesai bila

Pesan yang bisa dipulihkan sudah `recovered`, dan sisanya tercatat sebagai data yang memang ditolak.
