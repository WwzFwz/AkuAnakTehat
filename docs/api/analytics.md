# Agregasi untuk dashboard analitik

[Indeks kontrak](README.md)

analytics-dashboard membaca angka dari Aggregator, bukan dari shard. Aggregator menjalankan `GROUP BY` di setiap shard lalu menjumlahkannya. Hasilnya tidak di-cache, sehingga angkanya sama dengan hitungan langsung dari Audit API.

## GET /internal/analytics/summary

Header `X-Internal-Key` berisi kredensial analitik dari Secret `aggregator-analytics` kunci `ANALYTICS_KEY`. Kredensial ini hanya berlaku untuk rute `/internal/analytics/`.

| Parameter | Aturan |
| --- | --- |
| `from` | Opsional, RFC 3339, batas bawah inklusif `occurred_at` |
| `to` | Opsional, RFC 3339, batas atas eksklusif `occurred_at`, harus setelah `from` |
| `bucket` | Opsional, `hour` atau `day`, bawaan `day` |

Bila `from` atau `to` tidak diisi, rentangnya tidak dibatasi pada sisi itu. Tanpa keduanya, `totals` sama dengan jumlah item `/internal/audit/events` per `hazard_type`. Satu permintaan paling banyak menghasilkan 2000 bucket per jenis bahaya. Bila lebih, balasannya 400 `invalid_range`.

```json
{
  "from": null,
  "to": null,
  "bucket": "day",
  "generated_at": "2026-11-14T00:00:00Z",
  "total": 160,
  "totals": {"SEISMIC": 120, "TSUNAMI": 3, "VOLCANIC": 10, "WILDFIRE": 28, "COASTAL": 2},
  "series": [
    {"hazard_type": "SEISMIC", "points": [{"start": "2026-11-13T00:00:00Z", "count": 41}]}
  ],
  "by_severity": [
    {"hazard_type": "SEISMIC", "severity": "WASPADA", "count": 30}
  ],
  "by_area": [
    {"area_name": "Selatan Jawa", "hazard_type": "SEISMIC", "count": 12}
  ],
  "partial": false,
  "unavailable_units": []
}
```

| Field | Isi |
| --- | --- |
| `totals` | Jumlah HazardEvent per jenis bahaya. `TSUNAMI` adalah SEISMIC yang `attributes.tsunami_warnings`-nya berisi minimal satu warning |
| `total` | Jumlah SEISMIC, VOLCANIC, WILDFIRE, dan COASTAL. TSUNAMI tidak ditambahkan karena sudah termasuk SEISMIC |
| `series` | Jumlah kejadian per bucket waktu `occurred_at` untuk setiap jenis bahaya, termasuk TSUNAMI. Bucket tanpa kejadian tidak dikirim |
| `by_severity` | Jumlah per jenis bahaya dan severity |
| `by_area` | Jumlah per `area_name` dan jenis bahaya, diurutkan menurun menurut jumlah |

Bucket dihitung dalam UTC. `series` diurutkan menurut `hazard_type`, lalu `start`.

## Penanda belum lengkap

Bila ada shard yang primary dan replica-nya tidak terjangkau, jawaban tetap 200 dengan `partial: true`, dan `unavailable_units` berisi nama unitnya. Semua angka dalam jawaban itu hanya berasal dari unit yang terjangkau. analytics-dashboard wajib menampilkan penanda belum lengkap yang jelas selama `partial` bernilai `true`. Bila semua shard tidak terjangkau, balasannya 503 `dependency_unavailable`.

## Galat

Format galat M1, yaitu `{"error":"<code>","message":"...","correlation_id":"..."}`, dengan kode `invalid_query`, `invalid_range`, `invalid_bucket`, `invalid_credentials`, dan `dependency_unavailable`.
