# http

Route data/health/readiness, autentikasi, filter since, delay dan log JSON berkorelasi.

**Status:** diimplementasikan. Cakupan verifikasi mengikuti pengujian yang dirujuk di bawah.

Lihat README service dan `docs/api/mock-http.md` pada root repository untuk kontrak lengkap.

## Berkas implementasi

| Berkas | Tanggung jawab |
| --- | --- |
| [router.go](router.go) | Merakit rute dan rute health serta readiness. |
| [data.go](data.go) | `GET /volcanic-reports`: token data, filter since, delay, outage, dan mode breaking. |
| [admin.go](admin.go) | Rute admin, pemeriksaan `X-Admin-Key`, dan validasi body admin. |
| [common.go](common.go) | Helper respons HTTP, correlation ID, dan log JSON per request. |

## Verifikasi

Jalankan `go test ./...` dan `go vet ./...` dari root module service. Pengujian lintas service memerlukan stack aktif dan dijalankan terpisah dari unit test. Lihat [audit persyaratan](../../../../docs/requirements-audit.md) untuk pemetaan ke spesifikasi, lokasi bukti, dan batas yang belum terpenuhi.
