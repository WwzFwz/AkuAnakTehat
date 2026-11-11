# ShardSingleCopy

Prioritas P2. Menyala bila sebuah shard hanya punya satu salinan yang menjawab selama 2 menit.

## Artinya

Shard masih melayani baca dan tulis tanpa partial, tetapi satu kehilangan lagi membuatnya tidak
terjangkau. P1.6 meminta sistem tetap tahan saat kegagalan berikutnya terjadi, jadi salinan kedua
harus kembali.

## Periksa

1. Panel "Salinan sehat per shard" dan "Unit penyimpanan hidup" di dashboard Game Day: unit mana
   yang hilang, dan apakah role primary sudah pindah.
2. Pod shard itu dan node-nya:

   ```sh
   kubectl get nodes
   kubectl get pods -l cluster-name=pg-shard-<n> -o wide
   kubectl exec pg-shard-<n>-0 -- patronictl list
   ```

Biasanya satu node mati. Bila node itu memegang dua shard, alert ini menyala untuk keduanya.

## Selama window pemulihan

Jangan mengubah apa pun. Saat pod kembali, Patroni menyalin ulang replica dari primary sendiri.
Catat jam mulai dan unit yang hilang.

## Setelah window

Bila node tidak kembali, ganti node dengan `scripts/cluster/replace-node.sh` sesuai
`scripts/cluster/README.md`, supaya setiap shard kembali punya dua salinan.

## Selesai bila

Shard kembali punya dua salinan dan `patronictl list` menunjukkan replica dengan lag 0.
