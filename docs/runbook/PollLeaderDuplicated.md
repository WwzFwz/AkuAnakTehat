# PollLeaderDuplicated

Prioritas P2. Menyala bila lebih dari satu instance Aggregator menganggap dirinya leader sebuah
sumber selama 1 menit.

## Artinya

Instance lama yang sempat beku, terputus dari jaringan, atau jamnya bergeser belum sadar bahwa
partisinya sudah dicabut. Broker menolak transaksi leader lama itu (fencing), jadi data tidak
tersimpan dua kali. Yang tersisa hanya keyakinan instance lama, dan itu seharusnya cepat hilang.

## Periksa

1. Panel "Siklus polling ditolak (fenced)" di dashboard Game Day. Bila naik, fencing sedang bekerja.
2. Instance yang mengaku leader, di Prometheus:

   ```promql
   bnpb_poll_leader == 1
   ```

   Label `pod` dan `node` menunjukkan instance mana. Bandingkan dengan `kubectl get pods -o wide`.
3. Data tidak berlipat: `sum by (source) (rate(bnpb_ingest_records_total{outcome="stored"}[5m]))`
   tidak naik dua kali lipat.

## Selama window pemulihan

Jangan mengubah apa pun. Catat jam, pod, node, dan kenaikan siklus fenced. Ini bukti P2.4 dan P2.5.

## Setelah window

Bila dua leader bertahan lama tanpa siklus fenced, atau data tersimpan dua kali, simpan log kedua
instance untuk post-mortem.

## Selesai bila

"Leader per sumber" kembali tepat 1.
