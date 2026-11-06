# HTTP internal Aggregator

[Indeks kontrak](README.md)

Aggregator berjalan dengan minimal 3 instance di belakang Service `aggregator:9000`. Client API dan analytics-dashboard memanggilnya lewat Traefik, sehingga instance yang tidak sehat berhenti menerima permintaan.

## Transport dan autentikasi

| Pemanggil | Kredensial | Rute |
| --- | --- | --- |
| Client API | `X-Internal-Key` dari Secret `aggregator-internal` kunci `INTERNAL_KEY` | `/internal/hazards`, `/internal/unprocessed` |
| analytics-dashboard | `X-Internal-Key` dari Secret `aggregator-analytics` kunci `ANALYTICS_KEY` | `/internal/analytics/` |
| Pemeriksa asisten | `Authorization: Bearer` dari Secret `aggregator-audit` kunci `AUDIT_TOKEN` | `/internal/audit/`, lihat [Audit API](audit.md) |

Kredensial yang benar untuk rute lain ditolak 401 `invalid_credentials`. `X-Correlation-ID` diteruskan dan dikembalikan pada respons. Galat memakai bentuk M1 `{"error":"...","message":"...","correlation_id":"..."}`, kecuali Audit API yang mengikuti Lampiran A.

## Health

| Rute | Arti |
| --- | --- |
| `GET /health` | 200 selama proses hidup |
| `GET /ready` | 200 bila konfigurasi termuat dan instance tidak sedang berhenti. Tidak memeriksa shard, supaya satu shard mati tidak membuat semua instance dianggap tidak sehat |
| `GET /metrics` | Metrik Prometheus, lihat [metrik](metrics.md) |

Saat menerima SIGTERM, `/ready` langsung membalas 503, lalu instance menunggu `SHUTDOWN_DRAIN` (bawaan 5 detik) sebelum berhenti menerima koneksi.

## Daftar hazard

`GET /internal/hazards`

| Parameter | Aturan |
| --- | --- |
| `type` | Opsional: `SEISMIC`, `VOLCANIC`, `WILDFIRE`, atau `COASTAL` |
| `severity` | Opsional: `NORMAL`, `WASPADA`, `SIAGA`, `AWAS` |
| `since` | Opsional, RFC 3339, batas bawah inklusif `occurred_at` |
| `limit` | Bawaan 100, 1 sampai 500 |
| `cursor` | Cursor buram pasangan `occurred_at` dan `hazard_id`, dengan urutan turun |

```json
{
  "data": [],
  "next_cursor": "",
  "sources": [
    {"source": "BMKG", "status": "HEALTHY"},
    {"source": "PVMBG", "status": "DOWN", "stale_since": "2026-09-30T01:00:00Z"}
  ],
  "partial": false,
  "unavailable_units": []
}
```

Aggregator membaca semua shard bersamaan dengan batas waktu per shard, lalu menggabungkan hasilnya dengan k-way merge. Urutan dan cursor sama dengan M1, jadi halaman berikutnya tetap benar walau data berasal dari beberapa shard.

Bila shard tidak terjangkau, jawaban tetap 200 dengan `partial: true` dan `unavailable_units` terisi, bukan 500. Client API wajib meneruskan kedua field itu. `next_cursor` kosong berarti tidak ada halaman berikutnya. Status sumber untuk `SATELIT` dan `SENSOR_PANTAI` ikut tampil bila sudah pernah dilaporkan.

## Detail

`GET /internal/hazards/{hazard_id}` membaca shard pemilik dari primary, lalu dari replica bila primary tidak menjawab. Balasannya field HazardEvent beserta `sources`, atau 404 `not_found`. Bila kedua salinan tidak terjangkau, balasannya 503 `unit_unavailable` dengan header `Retry-After: 2`.

## Pesan gagal dan analitik

Rute `/internal/unprocessed` dijelaskan di [kontrak ops](ops.md), dan `/internal/analytics/summary` di [kontrak analitik](analytics.md).

## Galat

| Status | Kode |
| --- | --- |
| 400 | `invalid_query`, `invalid_type`, `invalid_severity`, `invalid_since`, `invalid_limit`, `invalid_cursor` |
| 401 | `invalid_credentials` |
| 404 | `not_found` |
| 429 | `overloaded`, dengan `Retry-After` |
| 503 | `unit_unavailable` atau `dependency_unavailable` |
