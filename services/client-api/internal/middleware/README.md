# middleware

[Panduan service](../../README.md) · [Peta repository](../../../../README.md)

Proteksi trafik inti dan batas resource jalur baca.

**Status:** diimplementasikan. Cakupan verifikasi mengikuti pengujian yang dirujuk di bawah.

## Kontrak dan alur

- Handler memanggil Limits.Enter setelah autentikasi; hasilnya release callback atau alasan penolakan.

## Dependensi

- sync dan time; identitas terverifikasi diberikan oleh handler HTTP.

## Aturan penting

- Kapasitas penuh segera429 dengan Retry-After, bukan antrean tanpa batas.
- Release semaphore harus terjadi pada semua jalur keluar.
- Batasi pertumbuhan state limiter; jangan menerima client_id arbitrer tanpa verifikasi.
- Catat penolakan terkontrol terpisah dari kegagalan5xx.

## Berkas implementasi

| Berkas | Tanggung jawab |
| --- | --- |
| [limits.go](limits.go) | Token bucket per identitas terverifikasi, slot dari `Admission`, dan pembatasan state limiter. |
| [admission.go](admission.go) | Kelas prioritas dari `sub` token (`field-team`, `bnpb-ops`, `media`) dan slot cadangan per instance. |
| [limits_test.go](limits_test.go) | Pengujian `TestLimitsDistinguishConcurrencyAndRateRejection`. |
| [admission_test.go](admission_test.go) | Pemetaan kelas, slot cadangan, dan pelepasan slot. |

## Kelas prioritas

Setiap instance melayani paling banyak `MAX_CONCURRENT` request sekaligus (bawaan 100).
`ADMISSION_RESERVED` slot (bawaan 20) hanya boleh dipakai Tim Lapangan dan BNPB Ops: Media
diterima selama lebih dari 20 slot masih kosong. Saat beban naik, Media ditolak lebih dulu
dengan 429 `upstream_overloaded` dan `Retry-After: 1`, sedangkan Tim Lapangan dan BNPB Ops tetap
dilayani sampai slot terakhir (P5.5). Subjek token yang tidak dikenal masuk kelas Media.

Slot dihitung per instance, karena Client API berjalan 2 sampai 5 instance mengikuti HPA, jadi
kapasitas total ikut bertambah saat instance bertambah. Batas laju tetap per subjek token,
sehingga semua pengguna Media berbagi satu bucket `RATE_LIMIT_RPS`.

## Perilaku dan batas saat ini

Timeout HTTP server dan ukuran header diatur di cmd/client-api/main.go. Timeout outbound 1,5 detik berada di adapter Aggregator. Package ini tidak menyediakan middleware timeout atau pembatas body generik.

## Verifikasi

Jalankan `go test ./...` dan `go vet ./...` dari root module service. Pengujian lintas service memerlukan stack aktif dan dijalankan terpisah dari unit test. Lihat [audit persyaratan](../../../../docs/requirements-audit.md) untuk pemetaan ke spesifikasi, lokasi bukti, dan batas yang belum terpenuhi.
