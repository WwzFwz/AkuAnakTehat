# notifier

[Peta repository](../../README.md) · [Kontrak consumer](../../docs/api/consumers.md) · [Peringatan Tim Lapangan](../../docs/api/alerts.md)

Mengirim peringatan ke Tim Lapangan dari dua jalur, mencatat tanda terimanya, dan tetap mempertahankan dedup persisten M1 untuk event biasa.

**Status:** diimplementasikan. Go 1.24.2; franz-go 1.18.1; modernc SQLite 1.36.1; golang-jwt 5.3.1. Satu module dan image mandiri, runtime non-root 10001, tanpa shared business package.

## Jalur

| Jalur | Masuk | Keluar |
| --- | --- | --- |
| Biasa | `bnpb.hazard-events.v1`, group `notifier`, empat sumber | Event SIAGA dan AWAS menjadi peringatan `regular`. Dedup `(hazard_id, version)` M1 tetap berlaku |
| Kritis | `bnpb.coastal.critical.v1`, group `bnpb-notifier-critical` | Event COASTAL kritis dari sensor-adapter menjadi peringatan `critical` tanpa menunggu PostgreSQL |

Kedua jalur menulis ke tabel `alerts` yang unik per `hazard_id` dan `severity`, jadi event kritis yang kemudian datang lagi lewat jalur biasa tidak dikirim dua kali. Posisi baca kedua jalur disimpan di SQLite yang sama, dalam transaksi penanda dedup untuk jalur biasa dan setelah baris peringatan untuk jalur kritis.

CLI Tim Lapangan menyambung ke `GET /v1/alerts/stream` dengan token `field-team` yang memiliki scope `alert:read`, lalu membalas setiap peringatan dengan `POST /v1/alerts/{alert_id}/receipt`. Peringatan tanpa tanda terima dikirim ulang tiap 3 detik selama perangkat tersambung, dan seluruh peringatan yang belum dikonfirmasi dikirim lagi saat perangkat menyambung ulang. Detailnya ada di [kontrak peringatan](../../docs/api/alerts.md).

Notifier tetap satu instance di Node A dengan SQLite di hostPath. Pod yang mati dimulai ulang di node yang sama dan melanjutkan dari posisi di SQLite. Bila pod pindah ke node dengan hostPath kosong, kedua topik dibaca ulang dari awal.

## Endpoint

| Rute | Akses | Isi |
| --- | --- | --- |
| `GET /v1/alerts/stream` | Publik lewat Traefik, JWT | SSE peringatan |
| `POST /v1/alerts/{alert_id}/receipt` | Publik lewat Traefik, JWT | Tanda terima |
| `GET /alerts` | Internal | Peringatan beserta tanda terima pertamanya, untuk rekonsiliasi |
| `GET /health`, `/ready`, `/processed` | Internal | Sama seperti M1 |
| `GET /metrics` | Prometheus | Metrik pada [kontrak metrik](../../docs/api/metrics.md) |

## Komponen

- [cmd/notifier](cmd/notifier/README.md): lifecycle dan wiring.
- [config](internal/config/README.md): config.go, termasuk konfigurasi jalur kritis dan stream.
- [contract](internal/contract/README.md): envelope event dan HazardEvent kanonik jalur kritis.
- [consumer](internal/consumer/README.md): konsumsi Kafka jalur biasa, retry, DLQ, offset, tracing, dan pengujian pemulihan.
- `internal/critical`: konsumsi `bnpb.coastal.critical.v1`.
- `internal/alerts`: tabel peringatan dan tanda terima, hub notifikasi stream, dan sender jalur biasa.
- `internal/stream`: SSE dan tanda terima.
- `internal/authn`: verifikasi JWT Ed25519 lokal, sama dengan Client API.
- [application](internal/application/README.md), [http](internal/http/README.md), [dedup](internal/dedup/README.md), [sender](internal/sender/README.md), [dlq](internal/dlq/README.md): komponen M1.

## Verifikasi

`go test ./...`, `go vet ./...`, dan `go test -race ./...` dari folder service. `make events-check` dari root menguji aliran sumber, replay, restart, DLQ, subscriber tambahan, consumer offline, serta outage broker. [Hasil](../../docs/evidence/events/README.md).
