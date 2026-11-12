# loadtest

[Peta repository](../../README.md)

Konfigurasi k6 untuk pengukuran P2. Hasil terbaru: [pengujian final](../../docs/evidence/final-2026-10-08/README.md).

**Status:** script menggunakan metrik terpisah untuk autentikasi, request bisnis, dan penolakan terkontrol. Runner menyimpan hasil nyata ke `docs/evidence/integration/load/`.

## Berkas dan tanggung jawab

| File | Tanggung jawab |
| --- | --- |
| `seismic-only.js` | Dua skenario seismic/volcanic berjalan bersamaan; p95 request seismic sukses <300 ms. |
| `sustained.js` | P2.6: VU dinaikkan selama `RAMP` (bawaan 60 s) sampai `VUS` (bawaan 10.000), lalu ditahan selama `DURATION` (bawaan 120 s). Token dari broker. |
| `outage.js` | Aktifkan outage PVMBG, verifikasi seismic tetap tersedia dengan BMKG sehat, ukur volcanic stale/unavailable, lalu verifikasi pemulihan. |
| `auth.js` | Mengambil token dari `token_broker.py`, meminta token baru sekali setelah 401, dan metrik error. |
| `token_broker.py` | Memegang satu token per klien untuk semua VU, login sekali, dan refresh di separuh umur token. Secret klien hanya ada di sini. |
| `run.py` | Runner Compose k6 0.57.0; PVMBG 3s, hasil JSON/text, dan pengukuran koneksi TCP nyata. |

## Kontrak dan alur

- Laporkan throughput, p50/p95/p99, error rate tanpa penolakan terkontrol, dan jumlah 429.
- Threshold BMKG-only p95 < 300 ms; error rate di luar penolakan terkontrol < 1%.

## Dependensi

- Client-api dan auth-service yang sudah berjalan; tidak mengakses database langsung.

## Aturan penting

- Dokumentasikan VU, koneksi, pola request, durasi, mesin, dan versi tooling; jangan menganggap VU selalu identik dengan koneksi aktif.
- Token dibagi antar VU lewat `token_broker.py`, karena Auth Service hanya menerima 20 request token per detik. Hanya broker yang merotasi refresh token, satu per satu, sehingga keluarga token tidak dicabut karena refresh bersamaan.
- Pisahkan login/refresh dan expected401 skenario expiry dari metrik request bisnis.
- Cache off menjadi baseline; cache on diuji hanya jika fitur tambahan sudah ada.

## Menjalankan

Cara yang dapat diulang dari root dengan stack aktif: `py scripts/loadtest/run.py`
(Windows) atau `make load-check` (POSIX, Python 3). Tidak perlu memasang k6 pada
host. Runner memakai image `grafana/k6:0.57.0`, membaca kredensial lokal yang
diabaikan Git, dan menyimpan output/summary. PVMBG dibuat ulang sementara dengan
delay tepat 3s lalu konfigurasi awalnya dipulihkan. Jalankan terpisah dari suite
lain karena skenario outage mengubah keadaan mock.

Runner menolak hasil dengan durasi HTTP negatif. Bila lingkungan container
menghasilkan anomali timer, jangan memakai angka tersebut sebagai bukti latency.
Untuk menjalankan k6 native pada host yang sama, pasang k6 0.57.0 dari rilis resmi
dan set `K6_BINARY` ke path executable (misalnya `$env:K6_BINARY = 'C:\tools\k6.exe'`),
lalu jalankan runner yang sama. Target HTTP memakai port loopback stack Docker;
sampling koneksi dan override delay tetap identik. Versi aktual dicatat pada
`environment.txt`; secret diteruskan melalui environment/file lokal, bukan argumen.

Gunakan direktori keluaran baru untuk menjaga bukti yang telah dirujuk laporan:

```powershell
py scripts/loadtest/run.py --output docs/evidence/demo-local/load
```

Opsi ini berlaku untuk k6 native dan container. Tanpa `--output`, lokasi lama
`docs/evidence/integration/load/` tetap dipakai dan berkas dengan nama sama diperbarui.

Hanya masa tahan yang dihitung sebagai periode sustained P2.6. Masa naik ada supaya
broker token dan Client API tidak menerima 10.000 koneksi baru dalam satu detik. Batas
waktu runner untuk sustained adalah `RAMP` ditambah `DURATION` ditambah margin 60 s.

Pada uji lokal dengan k6 v1.4.2 native di Windows, 10.000 VU memakai sekitar 3,3 sampai
4,1 GB memori k6. Sisakan memori sebesar itu di mesin k6, di luar VM cluster.

Untuk sustained, runner menghitung koneksi TCP ESTABLISHED ke port 8080 melalui
`/proc/net/tcp{,6}` tiap sekitar 1s. Minimal 50 koneksi harus teramati terus-menerus
selama >=60s; jumlah VU saja tidak dianggap bukti jumlah koneksi. Semua koneksi
tidak selalu memiliki request aktif pada saat bersamaan. Ini load model closed
loop, bukan jaminan kapasitas untuk arrival rate arbitrer.

Untuk menjalankan k6 sendiri tanpa runner, nyalakan broker token di terminal lain.
Broker membaca secret dari `env/demo-clients.json` dan hanya mendengar di
`127.0.0.1:8099`. Hentikan dengan Ctrl+C, lalu jumlah login, refresh, dan 429 dari
Auth Service tercetak:

```powershell
py scripts/loadtest/token_broker.py --auth-url http://127.0.0.1:8090
```

Lalu, dari root repository:

```powershell
$demo = Get-Content -Raw .\env\demo.env | ConvertFrom-StringData
$env:PVMBG_ADMIN_KEY = $demo.PVMBG_ADMIN_KEY
k6 run .\scripts\loadtest\seismic-only.js
k6 run .\scripts\loadtest\sustained.js
k6 run .\scripts\loadtest\outage.js
```

Override `VUS`, `RAMP`, `DURATION`, `SLEEP`, `OUTAGE_SECONDS`, `RECOVERY_SECONDS`,
`OUTAGE_VUS`, `RECOVERY_VUS`, and `K6_HTTP_TIMEOUT` through the environment when
needed. The runner forwards only this allowlist to both native k6 and the Docker
container; arbitrary environment variables, especially credentials, are not
forwarded as scenario options.

The runner deadline is dynamic. It remains at least 240 seconds for the default
scenarios and grows to the selected scenario duration plus a 60-second margin.
The outage deadline includes both `OUTAGE_SECONDS` and `RECOVERY_SECONDS`. Set
`K6_RUNNER_TIMEOUT` with a k6 duration such as `15m` to choose an explicit
deadline for a special run. The explicit deadline must cover the scenario and
the 60-second margin; shorter values are rejected before writing evidence or
changing the mock. For outage, the calculation also includes the two-second
offset before recovery starts. A `duration` argument passed directly to `run()`
takes precedence over `DURATION` for both k6 and the runner deadline.

Example short smoke configuration:

```powershell
$env:VUS = '1'
$env:DURATION = '5s'
$env:SLEEP = '0.2'
$env:OUTAGE_SECONDS = '20'
$env:RECOVERY_SECONDS = '30'
$env:OUTAGE_VUS = '1'
$env:RECOVERY_VUS = '1'
$env:K6_RUNNER_TIMEOUT = '2m'
py scripts/loadtest/run.py --output docs/evidence/loadtest-smoke --skip-connection-check
```

`--skip-connection-check` is only for short smoke runs. Do not use it for final
P2 evidence because the sustained 50-TCP requirement is then not measured.
Remove temporary overrides before a normal run. For a deterministic three-second
PVMBG delay, start the mock with `PVMBG_DELAY_MIN=3s` and
`PVMBG_DELAY_MAX=3s` before running `seismic-only.js`.

The scripts report p50/p95/p99 through k6 Trend metrics. HTTP `429` responses
are counted as `controlled_429` and excluded from both numerator and denominator
of `system_error_rate`. Authentication has its own `auth_error_rate`.
Authentication throttling happens in the broker and is written to `token-broker.json`
as `auth_429`, next to the number of logins and refreshes.
`business_requests` counts logical business responses, `successful_requests`
counts HTTP 200, and `business_latency` measures only HTTP 200; quick rejections
cannot improve its percentiles. HTTP totals still include auth, retries and control
requests and must not be reported as business throughput. `expired_access_retries`
counts the first 401 handled by refreshing. Tokens
and secrets are not placed in metric tags, checks, or output files. Do not use
`--http-debug=full`.

Metric semantics follow the [k6 metrics documentation](https://grafana.com/docs/k6/latest/using-k6/metrics/).

## Langkah implementasi dan verifikasi

- Verifikasi forwarding override dan perhitungan deadline tanpa Docker:

  ```powershell
  py -m unittest discover -s scripts/loadtest -p "test_*.py" -v
  ```

- Siapkan label metrik dan definisi denominator error rate.
- Simpan konfigurasi serta output mentah tersanitasi sebagai bukti.
