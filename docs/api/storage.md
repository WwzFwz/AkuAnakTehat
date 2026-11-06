# Penyimpanan

[Indeks kontrak](README.md)

Migrasi di `services/aggregator/migrations/` adalah sumber skema yang dapat dijalankan. Dokumen ini merangkum kepemilikan, pembagian shard, dan isi tabel. Data M1 tidak dipindahkan, karena M2 mulai dari shard kosong.

## Kepemilikan

| Store | Pemilik akses langsung | Pemakai lain |
| --- | --- | --- |
| 3 shard PostgreSQL, masing-masing primary dan replica | Aggregator dan Job migrasinya | Client API dan analytics-dashboard lewat HTTP Aggregator |
| Redis `auth-store` | Auth Service | Klien lewat endpoint token |
| Kafka | Broker | Penulis dan pembaca lewat protokol Kafka, lihat [topik](topics.md) |
| SQLite view dan dedup | Masing-masing consumer | Endpoint view milik service itu |
| Data mock di memori | Masing-masing mock | Aggregator lewat HTTP |

Di Kubernetes, kepemilikan ditegakkan NetworkPolicy. Hanya pod berlabel `bnpb.io/postgres-client: aggregator` yang dapat menghubungi port 5432 shard, dan hanya Auth Service yang dapat menghubungi Redis.

## Pembagian shard

```text
hazard_id = UUIDv5(namespace, source + "|" + source_ref_id)      (docs/api/hazard-event.md)
shard     = uint64 big-endian dari 8 byte pertama SHA-256(kunci) mod 3
```

| Data | Kunci shard |
| --- | --- |
| `hazard_events`, `outbox`, `held_keys` | `hazard_id` |
| `tsunami_warnings` | `hazard_id` gempa terkait, sehingga warning selalu berada di shard gempanya |
| `unprocessed` | `hazard_id` bila terbaca, selain itu `message_id`. Bila shard itu tidak terjangkau, baris disimpan di shard lain yang terjangkau |
| `field_reports` | `report_id` |
| `poll_positions`, `source_status`, `source_endpoint_status` | Ditulis ke semua shard. Pembaca memakai nilai terbaru dari shard yang terjangkau |

Hash memutus hubungan antara lokasi gempa dan lokasi simpan, sehingga jalur gempa yang padat tetap tersebar rata. Setiap node memegang dua dari tiga shard, dan penempatannya ditetapkan di `deploy/base/stores/postgres/placement.txt`.

## Tabel

| Tabel | Isi utama |
| --- | --- |
| `hazard_events` | Field HazardEvent, `version`, `content_hash`, `updated_at`, `last_seen_at`, serta `applied_stream` dan `applied_offset`, yaitu posisi Kafka terakhir yang mengubah baris itu. Pasangan source dan hazard_type dibatasi CHECK |
| `outbox` | Snapshot envelope per versi. Unik per `(hazard_id, version)`, dengan FK ke hazard. Satu relay aktif per shard lewat advisory lock |
| `tsunami_warnings` | Payload warning lengkap beserta posisi Kafka terakhir |
| `poll_positions` | Posisi polling per endpoint, hanya maju setelah data responsnya tersimpan |
| `unprocessed` | Payload `BYTEA` apa adanya, alasan, status `retrying`, `parked`, atau `recovered`, jumlah percobaan, jadwal percobaan berikutnya, dan lease klaim. Lihat [ops](ops.md) |
| `held_keys` | Hazard yang sedang ditahan dan pesan penahannya |
| `field_reports` | Laporan Tim Lapangan, unik per `report_id`, dengan hash isi untuk membedakan kiriman ulang dari konflik |
| `source_status`, `source_endpoint_status` | Status sumber seperti M1, ditambah baris `SATELIT` dan `SENSOR_PANTAI` |

Waktu disimpan sebagai `TIMESTAMPTZ` UTC dengan presisi mikrodetik. `ingested_at` berasal dari jam shard pemilik.

## Migrasi

Job `aggregator-migrate` menjalankan migrasi di setiap primary sebelum Aggregator mulai, dan mencoba lagi selama shard masih memilih primary. Di Kubernetes, Job ini juga membuat role dan database `bnpb` memakai kredensial superuser yang hanya ia terima. Aggregator sendiri tidak pernah menjalankan migrasi.
