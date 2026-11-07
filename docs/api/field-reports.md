# Laporan Tim Lapangan

[Indeks kontrak](README.md)

Tim Lapangan mengirim laporan lewat Client API. Client API baru membalas 202 setelah Kafka mengakui pesan dengan `acks=all`, lalu pekerja ingest Aggregator menyimpannya. Laporan bukan HazardEvent dan disimpan di tabel `field_reports` pada shard yang dipilih dari `report_id`.

## POST /field-reports

Client API juga menerima rute yang sama di `/v1/field-reports`. Keduanya membutuhkan JWT dengan scope `field-report:write`, yang hanya dimiliki klien `field-team`.

```http
POST /field-reports
Authorization: Bearer <jwt>
Content-Type: application/json
X-Correlation-ID: <opsional>
```

```json
{
  "report_id": "0199b1c2-8f00-7000-8000-00000000f001",
  "observed_at": "2026-11-14T00:10:00Z",
  "category": "damage",
  "area_name": "Palu",
  "latitude": -0.8917,
  "longitude": 119.8707,
  "description": "Jembatan utama retak, akses kendaraan berat ditutup.",
  "hazard_id": "e8d1426d-ef8c-584d-b474-9de17e748810"
}
```

| Field | Aturan |
| --- | --- |
| `report_id` | Wajib, UUID yang dibuat klien sebelum pengiriman pertama dan dipakai lagi saat mengirim ulang |
| `observed_at` | Wajib, RFC 3339, tidak lebih dari 5 menit di depan jam Client API |
| `category` | Wajib, `damage`, `casualty`, `evacuation`, `logistics`, atau `other` |
| `area_name` | Wajib, 1 sampai 200 karakter |
| `latitude`, `longitude` | Wajib, rentang -90 sampai 90 dan -180 sampai 180 |
| `description` | Wajib, 1 sampai 4000 karakter |
| `hazard_id` | Opsional, UUID HazardEvent terkait |

Body maksimal 16 KiB. Field yang tidak dikenal ditolak 400, supaya klien tahu isinya tidak disimpan.

### Balasan

| HTTP | Body | Arti |
| --- | --- | --- |
| 202 | `{"report_id":"...","status":"accepted","received_at":"..."}` | Kafka sudah mengakui pesan. Laporan tidak akan hilang |
| 400 | `{"error":"invalid_report"}` | Body tidak sesuai aturan |
| 401 | `{"error":"invalid_token"}` | Token tidak valid |
| 403 | `{"error":"insufficient_scope"}` | Klien tidak punya `field-report:write` |
| 413 | `{"error":"body_too_large"}` | Body di atas 16 KiB |
| 415 | `{"error":"unsupported_media_type"}` | Bukan `application/json` |
| 429 | `{"error":"rate_limited"}` dengan `Retry-After` | Kelas prioritas penuh |
| 503 | `{"error":"dependency_unavailable"}` dengan `Retry-After` | Kafka tidak mengakui pesan dalam 2 detik |

Client API tidak pernah membalas 202 sebelum ACK Kafka. Pengiriman ulang dengan `report_id` yang sama selalu dibalas 202 bila Kafka menerimanya, dan Aggregator hanya menyimpannya sekali.

## Pesan Kafka

Topik `bnpb.field-reports.v1`, kunci `report_id`, `kind=field_report`, `source=FIELD_REPORT`, dan header lain sesuai [kontrak topik](topics.md#header). `message_id` sama dengan `report_id`. Value berisi body permintaan yang sudah divalidasi, ditambah field berikut.

| Field | Isi |
| --- | --- |
| `client_id` | `sub` JWT pengirim |
| `received_at` | Waktu Client API menerima permintaan, RFC 3339 UTC |

## Penyimpanan

Pekerja ingest menyimpan laporan dengan `INSERT ... ON CONFLICT (report_id) DO NOTHING`. Bila `report_id` yang sama datang dengan isi berbeda, laporan pertama dipertahankan, dan metrik `bnpb_field_reports_total{outcome="conflict"}` bertambah. Laporan yang tidak lolos validasi Aggregator disimpan di `unprocessed` dengan `source=FIELD_REPORT`.

Jaminan jalurnya adalah at-least-once delivery dari klien ke Kafka, ditambah penerima idempotent dengan kunci `report_id`, sehingga efek akhirnya terjadi tepat sekali.
