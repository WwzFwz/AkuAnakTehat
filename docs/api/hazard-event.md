# HazardEvent dan envelope event

[Indeks kontrak](README.md)

Relay outbox Aggregator menulis envelope berikut ke `bnpb.hazard-events.v1` dalam urutan versi per hazard. Topik, kunci, dan partisinya ada di [kontrak topik](topics.md).

```json
{
  "schema_version": 1,
  "event_id": "0199a100-0000-7000-8000-000000000001",
  "event_type": "hazard.upserted",
  "hazard_id": "e8d1426d-ef8c-584d-b474-9de17e748810",
  "version": 1,
  "correlation_id": "demo-example",
  "published_at": "2026-09-30T01:00:01Z",
  "hazard": {
    "hazard_id": "e8d1426d-ef8c-584d-b474-9de17e748810",
    "source": "BMKG",
    "source_ref_id": "DEMO-E001",
    "hazard_type": "SEISMIC",
    "severity": "SIAGA",
    "area_name": "Wilayah Demo",
    "latitude": -7.5,
    "longitude": 110.4,
    "occurred_at": "2026-09-30T01:00:00Z",
    "ingested_at": "2026-09-30T01:00:01Z",
    "attributes": {"magnitude": 6.7, "depth_km": 10, "potential_tsunami": false}
  }
}
```

Contoh di atas sintetis, bukan bukti kejadian atau hasil pengujian.

## Nilai yang dikenal

| Field | Nilai |
| --- | --- |
| `source` | `BMKG`, `PVMBG`, `SATELIT`, `SENSOR_PANTAI` |
| `hazard_type` | `SEISMIC`, `VOLCANIC`, `WILDFIRE`, `COASTAL` |
| `severity` | `NORMAL`, `WASPADA`, `SIAGA`, `AWAS` |

Pasangan sumber dan jenis bahaya tetap. BMKG menghasilkan SEISMIC, PVMBG menghasilkan VOLCANIC, SATELIT menghasilkan WILDFIRE, dan SENSOR_PANTAI menghasilkan COASTAL. Ketiga consumer wajib menerima keempat sumber sebelum WILDFIRE dan COASTAL dialirkan. Sebelum itu, decoder lama akan melempar event baru ke DLQ.

## hazard_id

`hazard_id` adalah UUID versi 5, sehingga memproses ulang data yang sama selalu menghasilkan ID yang sama.

```text
namespace = e6173a9d-6905-5b06-bdfe-648577b84338
name      = source + "|" + source_ref_id      (byte UTF-8, tanpa normalisasi)
hazard_id = UUIDv5(namespace, name)           (teks huruf kecil dengan tanda hubung)
```

Namespace di atas adalah `UUIDv5(NAMESPACE_URL, "https://github.com/WwzFwz/AkuAnakTehat/hazard-id")`. Aggregator dan sensor-adapter wajib mengunci contoh berikut di tesnya masing-masing.

| source | source_ref_id | hazard_id |
| --- | --- | --- |
| `BMKG` | `DEMO-E001` | `e8d1426d-ef8c-584d-b474-9de17e748810` |
| `SATELIT` | `fire-0a41c7` | `3d6579af-1817-554e-9074-8530f89a72e2` |
| `SENSOR_PANTAI` | `buoy-01\|2026-11-14T00:00:00Z` | `37e12ab2-9343-5719-af7d-6e21e8043fcb` |

## Semantik

- `event_id` mengidentifikasi satu perubahan di outbox dan tidak berubah saat retry atau replay.
- `version` mulai dari 1 dan naik hanya ketika isi bisnis berubah. `hazard_id` pada envelope dan payload selalu sama.
- `published_at` adalah waktu Aggregator menyiapkan payload, bukan waktu ACK broker.
- `ingested_at` adalah waktu penerimaan pertama record logis menurut jam PostgreSQL shard pemiliknya, dan pembaruan tidak menggantinya. `occurred_at` berasal dari sumber.
- `attributes` mempertahankan nilai JSON asli, dan field yang tidak dikenal dibaca secara toleran. Perubahan destruktif memerlukan versi kontrak atau topik baru.
- Warning tsunami dimasukkan ke `attributes.tsunami_warnings` pada gempa terkait, diurutkan menurut `warning_id`. Dashboard analitik menghitung tsunami dari field ini.
- Ringkasan publik terdiri dari hazard_id, source, hazard_type, severity, area_name, occurred_at, dan ingested_at. source_ref_id, latitude, longitude, dan attributes termasuk data Mentah, termasuk untuk WILDFIRE dan COASTAL.

## WILDFIRE

Dibentuk fire-processor dari deteksi VIIRS sesuai Definisi Kebakaran pada spesifikasi M2.

| Field | Isi |
| --- | --- |
| `source` | `SATELIT` |
| `source_ref_id` | Identifier kebakaran yang stabil, berawalan `fire-` |
| `area_name` | Provinsi dengan titik pusat terdekat pada tabel `services/fire-processor/reference/` |
| `latitude`, `longitude` | Rata-rata aritmetika koordinat deteksi yang ikut dihitung |
| `occurred_at` | Waktu deteksi paling awal, yaitu `acq_date` digabung `acq_time` dalam UTC |
| `severity` | AWAS bila ≥ 20 deteksi atau total FRP ≥ 100 MW, SIAGA bila ≥ 6 deteksi atau total FRP ≥ 30 MW, selain itu WASPADA |

| Atribut | Isi |
| --- | --- |
| `detection_count` | Jumlah deteksi yang ikut dihitung |
| `satellites` | Daftar satelit pendeteksi tanpa duplikat, diurutkan |
| `max_confidence` | Confidence tertinggi dengan urutan `l` < `n` < `h` |
| `total_frp_mw` | Jumlah FRP dalam MW, dibulatkan 2 desimal |
| `detection_keys` | `satellite\|acq_date\|acq_time\|latitude\|longitude`, diurutkan menaik |
| `fire_status` | `active`, `shrunk`, `retracted`, atau `merged` |
| `merged_into` | Hanya pada `merged`: `source_ref_id` kebakaran yang menyerapnya |

`detection_keys` memakai teks token JSON dari feed apa adanya. Feed mengirim `acq_time`, `latitude`, dan `longitude` sebagai angka JSON, contohnya `"acq_time":7`, sehingga kuncinya berbentuk `N21|2026-11-14|7|0.91805|116.01947`. Token tidak boleh diubah ke float lalu dicetak ulang.

Kebakaran yang tersisa kurang dari 2 deteksi tidak dihapus. Event-nya diperbarui dengan `fire_status` bernilai `shrunk` atau `retracted`, dan selisihnya dengan referensi asisten dijelaskan di laporan P4.

Dua kebakaran yang tersambung oleh deteksi baru menjadi satu kebakaran. Kebakaran dengan deteksi tertua mempertahankan identitasnya, sedangkan yang lain tetap ada dengan `fire_status` bernilai `merged`, `detection_count` 0, dan `merged_into` berisi identitas penyerapnya. Dengan begitu satu kebakaran tetap berarti satu HazardEvent aktif dan tidak ada event yang dihapus.

`source_ref_id` adalah `fire-` ditambah 12 karakter heksadesimal pertama SHA-256 atas `detection_keys` pembentuk kebakaran, yaitu deteksi yang dimilikinya saat pertama kali berjumlah 2, diurutkan dan dipisahkan newline. Bila hash itu sudah dipakai, ditambahkan baris `#1`, `#2`, dan seterusnya. Pemrosesan mengikuti urutan offset, jadi memproses ulang data yang sama menghasilkan identitas yang sama.

## COASTAL

> **Asumsi.** Dokumen kontrak dasar Sensor Pantai belum diterima. Field observasi, nilai `quality`, rentang validasi, dan pemetaan severity di bagian ini disimpulkan dari analisis statis image Sensor Pantai. Image itu belum dijalankan untuk diamati. Bagian ini dikoreksi begitu dokumen resminya didapat. Daftar asumsinya ada di [catatan P5](../laporan-m2/catatan-p5-sensor-pantai.md).

Dibentuk sensor-adapter dari satu observasi Sensor Pantai yang lolos validasi kontrak.

| Field | Isi |
| --- | --- |
| `source` | `SENSOR_PANTAI` |
| `source_ref_id` | `station_id`, karakter `\|`, lalu `observed_at` persis seperti ditulis sensor. Observasi yang dikirim ulang menghasilkan HazardEvent yang sama |
| `area_name` | `province` stasiun dari `GET /v1/stations`, atau nama stasiun bila provinsi kosong |
| `latitude`, `longitude` | Koordinat stasiun |
| `occurred_at` | `observed_at` dalam UTC |
| `severity` | AWAS bila sensor menandai `critical`, SIAGA bila anomali muka laut ≥ 1,0 m atau tinggi gelombang ≥ 6,0 m, WASPADA bila ≥ 0,5 m atau ≥ 3,0 m, selain itu NORMAL |

| Atribut | Isi |
| --- | --- |
| `observation_id` | ID observasi dari sensor |
| `station_id`, `station_name` | Stasiun pengamat |
| `sea_level_anomaly_m` | Anomali muka laut dalam meter |
| `wave_height_m` | Tinggi gelombang dalam meter |
| `quality` | Kualitas menurut sensor, salah satu nilai `SENSOR_QUALITIES` |
| `critical` | Tanda kritis dari sensor. Event kritis juga dikirim ke `bnpb.coastal.critical.v1` |

Observasi yang melanggar kontrak tidak menjadi HazardEvent. sensor-adapter mengirimnya sebagai `contract_violation` dengan byte asli dan alasan di header `violation_reason`, lalu Aggregator menyimpannya di `unprocessed`. Alasannya adalah `missing_field`, `wrong_type`, `out_of_range`, `unknown_station`, `future_observed_at`, `bad_quality`, `malformed_item`, `truncated_response`, atau `malformed_response`. Event kritis yang melanggar kontrak ikut disisihkan dan tidak dikirim ke Notifier.

## Pesan HazardEvent kanonik

fire-processor dan sensor-adapter mengirim HazardEvent kanonik ke `bnpb.ingest.raw.v1` dengan `kind=canonical_hazard`, kunci `hazard_id`, dan header pada [kontrak topik](topics.md#header). Value berisi field HazardEvent tanpa `ingested_at`.

```json
{
  "hazard_id": "3d6579af-1817-554e-9074-8530f89a72e2",
  "source": "SATELIT",
  "source_ref_id": "fire-0a41c7",
  "hazard_type": "WILDFIRE",
  "severity": "SIAGA",
  "area_name": "Kalimantan Tengah",
  "latitude": -2.51234,
  "longitude": 113.8045,
  "occurred_at": "2026-11-12T02:43:00Z",
  "attributes": {"detection_count": 6, "satellites": ["N20", "N21"], "max_confidence": "h", "total_frp_mw": 41.45, "detection_keys": ["N20|2026-11-12|243|-2.51230|113.80440"], "fire_status": "active"}
}
```

Aggregator menghitung ulang `hazard_id` dan menolak pesan yang tidak cocok. Penolakan disimpan di `unprocessed` dengan alasan `hazard_id_mismatch`. Pesan yang sama yang diterima berulang tidak menaikkan versi, karena content hash isinya sama.

Pengirim wajib menulis pesan untuk satu `hazard_id` secara berurutan. Aggregator menyimpan offset Kafka terakhir yang diterapkan per hazard, dan pesan lama dari partisi yang sama yang datang kembali setelah pesan baru tidak menimpa isi yang lebih baru.

## Delivery dan consumer

Delivery bersifat at-least-once. Dashboard, Notifier, dan Pemda memakai group berbeda dan menyelesaikan efek persisten sebelum commit offset. Dashboard dan Pemda hanya menerapkan versi yang lebih baru. Topik DLQ `bnpb.hazard-events.v1.dlq` tetap dipakai ketiga consumer dengan header M1 yang dijelaskan di [kontrak consumer](consumers.md).
