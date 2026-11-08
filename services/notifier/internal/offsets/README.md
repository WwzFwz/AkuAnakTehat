# offsets

Memulai setiap partisi yang diberikan ke consumer dari `next_offset` di SQLite lewat `AdjustFetchOffsetsFn`, bukan dari committed offset group. Partisi tanpa posisi dibaca dari awal, jadi file SQLite yang hilang membangun ulang state dari Kafka dan tidak meninggalkan celah. Dipakai consumer jalur biasa dan jalur kritis. Tes unit ada di offsets_test.go, tes dengan kfake ada di consumer/rebuild_test.go dan critical/consumer_test.go.
