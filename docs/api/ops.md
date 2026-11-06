# Pesan gagal dan pemrosesan ulang

[Indeks kontrak](README.md)

Pesan yang tidak bisa diproses disimpan utuh di tabel `unprocessed` pada shard PostgreSQL. Hanya BNPB Internal Ops yang boleh memeriksanya lewat Client API, sedangkan Audit API membacanya dengan token sendiri.

## Status

| Status | `retryable` | Arti | Perlakuan |
| --- | --- | --- | --- |
| `retrying` | `true` | Bisa berhasil bila dicoba lagi tanpa perubahan sistem | Dicoba otomatis dengan backoff eksponensial, mulai 5 detik dan paling lama 5 menit |
| `parked` | `false` | Tidak akan berhasil tanpa perubahan sistem | Tidak dicoba otomatis. Diproses ulang setelah sistem disesuaikan |
| `recovered` | | Sudah berhasil diterapkan atau sudah tergantikan data yang lebih baru | Tidak tampil di daftar dan Audit API |

`retrying` yang gagal 20 kali berpindah ke `parked` dengan alasan aslinya.

## Alasan

| Alasan | Status | Contoh penyebab |
| --- | --- | --- |
| `oversized` | `parked` | Body di atas 15 MiB. Yang tersimpan hanya 1 MiB pertama, ukuran asli, dan SHA-256 |
| `invalid_utf8` | `parked` | Byte bukan UTF-8 yang valid |
| `too_deep` | `parked` | Kedalaman JSON lebih dari 64 tingkat |
| `truncated` | `parked` | JSON berakhir sebelum selesai |
| `malformed` | `parked` | JSON tidak valid, atau bentuk akar bukan array |
| `schema_incompatible: <detail>` | `parked` | Field wajib hilang, berganti nama, atau berganti tipe |
| `invalid_value: <detail>` | `parked` | Nilai di luar rentang, misalnya magnitude 12 |
| `unknown_reference: <detail>` | `parked` | `volcano_id` tidak ada di tabel referensi |
| `contract_violation: <detail>` | `parked` | Data Sensor Pantai yang ditolak sensor-adapter |
| `hazard_id_mismatch` | `parked` | `hazard_id` pesan kanonik tidak sesuai rumus |
| `event_too_large` | `parked` | Envelope event melebihi 4 MiB |
| `unknown_kind` | `parked` | Header `kind` tidak dikenal |
| `storage_unavailable` | `retrying` | Shard tujuan gagal menyimpan setelah percobaan di dalam proses habis |
| `held_behind: <message_id>` | `retrying` | Ada pesan lain untuk `source_ref_id` yang sama yang masih tertahan |

Contoh `detail` untuk perubahan skema adalah `field 'alert_level' berubah dari string menjadi number` dan `field wajib 'report_id' hilang`. Daftar perubahan yang diterima otomatis ada di README utama dan laporan P3.

## Pemilahan dan urutan

- Pemeriksaan ukuran, UTF-8, kedalaman, dan sintaks dilakukan atas seluruh body sebelum decode. Bila gagal, satu baris dicatat dengan `message_id` pesan.
- Bila body adalah array JSON yang valid, setiap elemen diproses sendiri. Elemen yang gagal dicatat dengan `message_id` berbentuk `<message_id>#<indeks>` dan payload berisi byte elemen itu saja, sedangkan elemen lain tetap diproses.
- Bila kunci elemen yang gagal masih terbaca, pesan berikutnya untuk `source_ref_id` yang sama ikut ditahan dengan status `retrying` dan alasan `held_behind`. Pesan itu dilepas setelah pesan penahannya pulih.
- Pemrosesan ulang berjalan urut `received_at`, lalu `message_id`. Content hash mencegah versi ganda, dan offset Kafka yang tersimpan per hazard mencegah data lama menimpa data yang lebih baru.

## Menyesuaikan sistem sebelum proses ulang

Perubahan skema yang sudah ditinjau tim dinyatakan di `SCHEMA_ADAPTATIONS` pada ConfigMap Aggregator, lalu Aggregator di-rollout ulang. Aturan dipisahkan titik koma, dan aturan yang tidak dikenal menghentikan proses saat mulai.

| Aturan | Arti |
| --- | --- |
| `rename:<endpoint>:<dari>:<ke>` | Field `<dari>` dibaca sebagai `<ke>`, misalnya `rename:pvmbg.volcanic-reports:level:alert_level` |
| `level_number:<endpoint>:<field>` | Angka 1 sampai 4 di `<field>` dibaca sebagai Normal, Waspada, Siaga, dan Awas |

Setelah rollout selesai, `POST /v1/ops/unprocessed/reprocess` memproses ulang pesan yang tertahan. Perubahan yang belum dinyatakan tetap `parked`, karena sistem tidak menebak arti field baru.

Record yang sama yang diambil ulang di setiap siklus polling hanya disimpan sekali selama masih terbuka, dengan pembanding hazard dan SHA-256 payload.

## Rute Client API untuk BNPB Internal Ops

Rute berikut dilayani Client API dan diteruskan ke Aggregator dengan kredensial internal. Client API memeriksa scope lebih dulu dan membalas 403 `insufficient_scope` untuk klien lain.

| Rute | Scope | Rute Aggregator |
| --- | --- | --- |
| `GET /v1/ops/unprocessed?source=&status=&limit=&cursor=` | `ops:failed:read` | `GET /internal/unprocessed` |
| `GET /v1/ops/unprocessed/{message_id}/payload` | `ops:failed:read` | `GET /internal/unprocessed/{message_id}/payload` |
| `POST /v1/ops/unprocessed/reprocess` | `ops:failed:write` | `POST /internal/unprocessed/reprocess` |

### Daftar

`status` opsional, bernilai `retrying` atau `parked`. `limit` 1 sampai 1000, bawaan 100. Urutan dan cursor sama dengan Audit API, dan item memuat field Audit API ditambah field berikut.

```json
{
  "items": [
    {
      "message_id": "0199b1c2-8f00-7000-8000-00000000a001#3",
      "source": "PVMBG",
      "received_at": "2026-11-12T02:40:11Z",
      "reason": "schema_incompatible: field 'alert_level' berubah dari string menjadi number",
      "retryable": false,
      "attempts": 1,
      "status": "parked",
      "kind": "poll_response",
      "endpoint": "pvmbg.volcanic-reports",
      "correlation_id": "4f1c...",
      "source_ref_id": "VR-0042",
      "last_attempt_at": "2026-11-12T02:40:11Z",
      "payload_size": 412,
      "payload_sha256": "9b2e...",
      "payload_truncated": false
    }
  ],
  "next_cursor": null,
  "partial": false,
  "unavailable_units": []
}
```

`source_ref_id` bernilai `null` bila kuncinya tidak terbaca.

### Payload

Membalas byte payload apa adanya dengan `Content-Type: application/octet-stream`, `X-Payload-Sha256`, dan `X-Payload-Truncated`. Bila pesan tidak ada, balasannya 404 `not_found`.

### Proses ulang

Body JSON opsional `{"source":"PVMBG","limit":500}`. `limit` 1 sampai 1000, bawaan 500. Pesan `parked` dan `retrying` diproses urut, lalu jawaban dikirim setelah semuanya selesai.

```json
{"selected": 12, "recovered": 11, "still_unprocessed": 1, "remaining": 0, "partial": false, "unavailable_units": []}
```

`remaining` adalah jumlah pesan yang belum terambil karena batas `limit`, jadi pemanggil mengulang sampai nilainya 0. Proses ulang aman dijalankan bersamaan di beberapa instance, karena setiap baris dikunci dengan `FOR UPDATE SKIP LOCKED`.

## Galat rute Aggregator

Rute `/internal/unprocessed` memakai format galat M1, yaitu `{"error":"<code>","message":"...","correlation_id":"..."}`, dengan kode `invalid_query`, `invalid_limit`, `invalid_cursor`, `invalid_status`, `invalid_body`, `not_found`, `invalid_credentials`, dan `dependency_unavailable`.
