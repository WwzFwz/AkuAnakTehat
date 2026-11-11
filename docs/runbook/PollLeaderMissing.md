# PollLeaderMissing

Prioritas P1. Menyala bila tidak ada instance Aggregator yang memegang polling sebuah sumber selama
1 menit.

## Artinya

Leader dipilih lewat consumer group `bnpb-poll-leader` di topik `bnpb.poll.control.v1`, satu
partisi per sumber, dengan `LEADER_SESSION_TIMEOUT=10s`. Pergantian leader biasa selesai dalam
puluhan detik, dan P2.3 meminta leader baru dalam 60 detik. Selama tidak ada leader, data baru
sumber itu tidak diambil. Klien tetap dijawab dengan data lama dan status sumber di `sources`.

Bila tidak ada satu pun pod Aggregator yang terbaca Prometheus, metriknya hilang dan alert ini tidak
menyala. Kasus itu ditangkap [ScrapeTargetDown](ScrapeTargetDown.md).

## Periksa

1. Panel "Leader per sumber" dan "Lag ingest p95" di dashboard Game Day.
2. Pod Aggregator dan broker Kafka. Pemilihan leader butuh Kafka, jadi dua broker hilang juga
   menghentikannya:

   ```sh
   kubectl get pods -l app.kubernetes.io/name=aggregator -o wide
   kubectl get pods -l app.kubernetes.io/name=kafka -o wide
   ```

3. Log pemilihan leader:

   ```sh
   kubectl logs -l app.kubernetes.io/name=aggregator --since=10m --prefix | grep -i leader
   ```

## Selama window pemulihan

Jangan mengubah apa pun. Catat jam leader hilang dan jam leader baru muncul. Selisihnya adalah bukti
P2.3.

## Setelah window

Bila leader tidak kembali padahal Aggregator dan Kafka hidup, simpan log Aggregator dan keluaran
`kubectl get pods -o wide` untuk post-mortem.

## Selesai bila

"Leader per sumber" kembali 1 dan lag ingest turun.
