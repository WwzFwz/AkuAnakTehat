# observability

Metrik Prometheus dan trace OpenTelemetry PVMBG Mock sesuai `docs/api/metrics.md` pada root repository.

## Berkas implementasi

| Berkas | Tanggung jawab |
| --- | --- |
| [metrics.go](metrics.go) | `bnpb_http_requests_total` dan `bnpb_http_request_duration_seconds` dengan label pola rute, serta handler `GET /metrics`. Path yang tidak dikenal berlabel `route="unmatched"` agar jumlah seri tetap terbatas. |
| [tracing.go](tracing.go) | Ekspor span lewat OTLP HTTP bila `OTEL_EXPORTER_OTLP_ENDPOINT` terisi, span server yang melanjutkan `traceparent` dari pemanggil, dan trace ID untuk log. |

Mock tidak memanggil dependensi lain dan tidak memakai Kafka, jadi metrik keluar dan Kafka dari kontrak tidak didaftarkan.

## Verifikasi

`go test ./...` dari root module service.
