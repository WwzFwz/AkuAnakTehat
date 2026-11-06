# Audit API

[Indeks kontrak](README.md)

Kontrak ini mengikuti Lampiran A spesifikasi M2 dan menambahkan keputusan yang tidak ditetapkan di sana. Nama field, format galat, dan urutan mengikuti Lampiran A persis.

## Akses

- Rute `GET /internal/audit/*` dilayani Aggregator dan dibuka Traefik pada titik masuk yang sama dengan Client API. Rute `/internal/*` lain tidak dibuka Traefik.
- Header `Authorization: Bearer <audit-token>`. Token hanya dibaca dari Secret `aggregator-audit` kunci `AUDIT_TOKEN`, dan dibandingkan dengan waktu konstan.
- Token audit tidak berlaku untuk rute Aggregator lain, dan kredensial internal Client API tidak berlaku untuk Audit API.
- Semua respons `Content-Type: application/json`, waktu ISO 8601 UTC berakhiran `Z`, dan tidak di-cache.
- Paling banyak 4 permintaan audit diproses bersamaan per instance. Permintaan berikutnya mendapat 429 dengan `Retry-After: 1`.

## Galat

```json
{"error": {"code": "unauthorized", "message": "token tidak valid"}}
```

| HTTP | `code` | Kapan |
| --- | --- | --- |
| 400 | `bad_request` | Parameter tidak dikenal, nilai tidak valid, cursor rusak, atau parameter wajib hilang |
| 401 | `unauthorized` | Token hilang atau salah |
| 404 | `not_found` | `hazard_id` tidak ada pada salinan yang terjangkau |
| 429 | `too_many_requests` | Batas permintaan bersamaan terlampaui |
| 503 | `unavailable` | Tidak ada satu pun unit penyimpanan yang terjangkau |

Bila hanya sebagian unit yang tidak terjangkau, endpoint tetap membalas 200 dengan `partial: true` dan `unavailable_units` berisi nama unit tersebut.

## Unit penyimpanan

Unit adalah satu salinan satu shard. Shard bernomor 1 sampai jumlah shard. Anggota pertama StatefulSet shard bernama `shard-<n>`, dan anggota kedua bernama `shard-<n>-r1`. Nama unit tidak berubah saat failover, tetapi `role` ikut berubah.

Sebuah shard dianggap tidak terjangkau bila primary dan replica-nya sama-sama tidak membalas sebelum batas waktu per shard. Saat itu `unavailable_units` berisi nama unit primary terakhir yang diketahui, misalnya `shard-2`. Bila jawaban datang dari replica, respons tidak ditandai partial, karena replikasi synchronous menjamin replica memegang semua data yang sudah di-commit.

## GET /internal/audit/events

| Parameter | Aturan |
| --- | --- |
| `source` | Opsional, salah satu nilai `source` HazardEvent |
| `since` | Opsional, RFC 3339. Menyaring `ingested_at >= since` |
| `limit` | Opsional, bawaan 100, 1 sampai 1000 |
| `cursor` | Opsional, string buram dari `next_cursor` |

Urutan menaik menurut `ingested_at`, lalu `hazard_id`. Kedua kunci itu disimpan di cursor dengan presisi mikrodetik. Item memuat seluruh field HazardEvent tanpa metadata internal seperti `version` atau content hash. `next_cursor` bernilai `null` pada halaman terakhir.

```json
{"items": [], "next_cursor": null, "partial": false, "unavailable_units": []}
```

Halaman yang dijawab dengan `partial: true` tidak memuat data unit yang hilang, dan cursor-nya tetap maju. Pemeriksa yang butuh angka lengkap harus mengulang dari awal setelah semua unit kembali.

## GET /internal/audit/checksum

| Parameter | Aturan |
| --- | --- |
| `source` | Wajib, salah satu nilai `source` HazardEvent |

`checksum` adalah SHA-256 atas seluruh `source_ref_id` HazardEvent pada sumber itu, diurutkan menaik menurut urutan byte UTF-8, digabung dengan karakter newline tanpa newline di akhir, lalu ditulis sebagai 64 karakter heksadesimal huruf kecil. Himpunan kosong menghasilkan SHA-256 dari string kosong dengan `count: 0`. `as_of` adalah waktu jawaban disusun.

```json
{"source": "SATELIT", "count": 12843, "checksum": "7e18...", "algorithm": "sha256", "as_of": "2026-11-12T03:00:00Z", "partial": false, "unavailable_units": []}
```

Record katalog historis memakai `source=BMKG`, jadi checksum BMKG mencakup katalog dan data BMKG Mock yang sedang berjalan. Pembandingan dengan checksum asisten dilakukan dengan generator BMKG Mock dimatikan.

## GET /internal/audit/location

| Parameter | Aturan |
| --- | --- |
| `hazard_id` | Wajib |

```json
{
  "hazard_id": "e8d1426d-ef8c-584d-b474-9de17e748810",
  "locations": [
    {"node": "node-b", "unit": "shard-2", "role": "primary"},
    {"node": "node-a", "unit": "shard-2-r1", "role": "replica"}
  ],
  "partial": false
}
```

Shard dihitung dari `hazard_id` tanpa pencarian. `node` diambil dari `spec.nodeName` pod lewat API Kubernetes, dan `role` dari label `patroni-role`. Label Patroni `master` atau `primary` dipetakan menjadi `primary`, sedangkan nilai lain menjadi `replica`. Salinan yang pod-nya tidak ada atau tidak Ready tidak dicantumkan, dan `partial` menjadi `true`.

Bila shard pemilik tidak terjangkau, keberadaan hazard tidak bisa dipastikan. Endpoint tetap membalas 200 dengan lokasi yang diketahui dan `partial: true`, bukan 404.

## GET /internal/audit/unprocessed

| Parameter | Aturan |
| --- | --- |
| `source` | Opsional, nilai header `source` pesan |
| `limit` | Opsional, bawaan 100, 1 sampai 1000 |
| `cursor` | Opsional, string buram dari `next_cursor` |

Mengembalikan pesan berstatus `retrying` atau `parked`, diurutkan menaik menurut `received_at`, lalu `message_id`. Pesan yang sudah pulih tidak muncul lagi. Arti status dan alasan ada di [kontrak ops](ops.md).

```json
{
  "items": [
    {"message_id": "msg-31c9", "source": "PVMBG", "received_at": "2026-11-12T02:40:11Z", "reason": "schema_incompatible: field 'level' berubah dari number menjadi string", "retryable": false, "attempts": 3, "status": "parked"}
  ],
  "next_cursor": null
}
```

Contoh Lampiran A tidak memuat `partial`, jadi field `partial` dan `unavailable_units` hanya ditambahkan bila ada unit yang tidak terjangkau.
