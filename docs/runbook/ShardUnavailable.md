# ShardUnavailable

Prioritas P1. Menyala bila sebuah shard tidak punya salinan yang menjawab selama 1 menit.

## Artinya

Primary dan replica shard itu sama-sama tidak menjawab. Bacaan dijawab `partial: true` dengan
`unavailable_units` berisi unit shard itu. Tulisan ke shard itu menjadi pesan `retrying` beralasan
`storage_unavailable`, disimpan di shard lain, lalu diterapkan setelah shard kembali. Jalur
peringatan kritis tidak terdampak, karena tidak bergantung pada PostgreSQL.

## Periksa

1. Baris "Penyimpanan" di dashboard Game Day: shard mana yang 0, unit mana yang mati, dan berapa
   jawaban partial.
2. Pod shard itu dan node-nya:

   ```sh
   kubectl get nodes
   kubectl get pods -l cluster-name=pg-shard-<n> -o wide
   kubectl exec pg-shard-<n>-0 -- patronictl list
   ```

Setiap node memegang dua dari tiga shard, jadi kedua salinan hilang berarti dua node mati, atau
kedua pod shard itu mati bersamaan.

## Selama window pemulihan

Jangan menghapus pod, PVC, atau mengubah Patroni. Patroni memilih primary sendiri begitu salah satu
anggota kembali. Catat jam mulai dan contoh correlation ID dari jawaban partial.

## Setelah window

Bila node tidak kembali, ganti node dengan `scripts/cluster/replace-node.sh` sesuai
`scripts/cluster/README.md`. Pesan `storage_unavailable` dicoba lagi otomatis, jadi tidak perlu
diproses ulang manual.

## Selesai bila

Shard punya paling sedikit satu salinan, jawaban partial berhenti, dan
[UnprocessedMessagesRetrying](UnprocessedMessagesRetrying.md) tidak menyala.
