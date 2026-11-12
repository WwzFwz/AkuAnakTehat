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
| `rolling_update.py` | P2.8: mengganti image Aggregator lalu rollback selama `sustained.js` berjalan, dan lulus hanya bila tidak ada permintaan yang gagal. |
| `scale_during_load.py` | P2.6: menjalankan `sustained.js` sambil mengubah Aggregator 3, 5, lalu 2 selama masa tahan, lalu memulihkan jumlah replika awal. |
| `throughput.js` | P2.7: VU tetap tanpa jeda membaca `/v1/hazards/seismic`, sehingga Aggregator yang menentukan laju. |
| `throughput_ratio.py` | P2.7: mengukur `throughput.js` dengan 1 lalu 3 Aggregator dan menulis rasionya ke `ratio.json`. |
| `token_broker.py` | Memegang satu token per klien untuk semua VU, login sekali, dan refresh di separuh umur token. Secret klien hanya ada di sini. |
| `run.py` | Runner k6 native ke cluster: PVMBG 3 s lewat kubectl, broker token, hasil JSON dan teks, serta jumlah koneksi dari mesin k6. |

## Kontrak dan alur

- Laporkan throughput, p50/p95/p99, error rate tanpa penolakan terkontrol, dan jumlah 429.
- Threshold BMKG-only p95 < 300 ms; error rate di luar penolakan terkontrol < 1%.

## Dependensi

- Cluster dengan Client API, Auth Service, dan PVMBG Mock yang berjalan, `kubectl`, dan k6 native. Tidak mengakses database langsung.

## Aturan penting

- Dokumentasikan VU, koneksi, pola request, durasi, mesin, dan versi tooling; jangan menganggap VU selalu identik dengan koneksi aktif.
- Token dibagi antar VU lewat `token_broker.py`, karena Auth Service hanya menerima 20 request token per detik. Hanya broker yang merotasi refresh token, satu per satu, sehingga keluarga token tidak dicabut karena refresh bersamaan.
- Pisahkan login/refresh dan expected401 skenario expiry dari metrik request bisnis.
- Cache off menjadi baseline; cache on diuji hanya jika fitur tambahan sudah ada.

## Menjalankan

k6 berjalan native di mesin di luar cluster, tidak di dalam pod atau container. k6 di
container pernah menghasilkan durasi negatif pada M1, dan runner tetap menolak hasil
seperti itu. Pasang k6 dari rilis resmi, lalu set `K6_BINARY` bila `k6` tidak ada di
`PATH`. `kubectl` harus sudah mengarah ke cluster.

Dari root repository:

```powershell
$env:API_URL = 'http://192.168.56.11:30080'
py scripts/loadtest/run.py --output docs/evidence/m2-<tanggal>/load
```

`API_URL` adalah titik masuk Traefik. Client API (`/v1`) dan Auth Service
(`/oauth/token`) dicapai lewat alamat yang sama. Runner berurutan:

1. Menulis versi k6, versi kubectl, daftar node, dan `API_URL` ke `environment.txt`.
2. Membaca delay PVMBG saat ini, mengubahnya menjadi tepat 3 s dengan `kubectl set env`,
   lalu menunggu rollout dan 10 s supaya Aggregator sempat polling. Delay lama dipulihkan
   di akhir, juga bila run gagal. Mock mulai ulang, jadi data di memorinya hilang.
3. Membuka admin PVMBG di `127.0.0.1:18082` lewat `kubectl port-forward`, karena Traefik
   tidak meneruskan rute admin. Cluster memakai `ADMIN_KEY_REQUIRED=false`, jadi
   `PVMBG_ADMIN_KEY` tidak perlu diisi.
4. Menyalakan broker token, lalu menjalankan `seismic-only`, `sustained`, dan `outage`.
5. Menulis jumlah login, refresh, dan 429 dari Auth Service ke `token-broker.json`.

Gunakan direktori keluaran baru untuk menjaga bukti yang sudah dirujuk laporan. Namespace
bawaannya `sistem-informasi-kebencanaan-bnpb`, dan bisa diganti lewat `KUBE_NAMESPACE`.

Hanya masa tahan yang dihitung sebagai periode sustained P2.6. Masa naik ada supaya
broker token dan Client API tidak menerima 10.000 koneksi baru dalam satu detik.

Pada uji lokal dengan k6 v1.4.2 native di Windows, 10.000 VU memakai sekitar 3,3 sampai
4,1 GB memori k6. Sisakan memori sebesar itu di mesin k6, di luar VM cluster.

### Jumlah koneksi

Selama sustained, runner membaca `netstat -an` di mesin k6 tiap sekitar 1 s dan menghitung
koneksi ESTABLISHED ke alamat dan port `API_URL`. Hasilnya ada di `connections.json`.
Minimal 50 koneksi harus teramati terus-menerus selama 60 s atau lebih, karena jumlah VU
saja tidak dianggap bukti jumlah koneksi.

Koneksi dihitung di mesin k6, bukan di pod. Dari luar cluster koneksi k6 berakhir di
Traefik, sehingga pod Client API tidak pernah melihatnya. Angka ini adalah koneksi dari
generator beban ke titik masuk, dan tidak semua koneksi selalu membawa request aktif. Ini
load model closed loop, bukan jaminan kapasitas untuk arrival rate sembarang.

### Override dan batas waktu

`VUS`, `RAMP`, `DURATION`, `SLEEP`, `OUTAGE_SECONDS`, `RECOVERY_SECONDS`, `OUTAGE_VUS`,
`RECOVERY_VUS`, dan `K6_HTTP_TIMEOUT` diteruskan ke k6 lewat environment. Secret klien
tidak pernah diteruskan, karena hanya broker yang membacanya.

Batas waktu runner paling sedikit 240 s, dan bertambah menjadi durasi skenario ditambah
margin 60 s. Untuk sustained durasinya `RAMP` ditambah `DURATION`. Untuk outage durasinya
`OUTAGE_SECONDS` ditambah `RECOVERY_SECONDS` ditambah 2 s. `K6_RUNNER_TIMEOUT`, misalnya
`15m`, memilih batas sendiri. Nilai yang lebih pendek dari durasi ditambah margin ditolak
sebelum runner menulis bukti atau mengubah cluster.

Contoh uji asap singkat:

```powershell
$env:VUS = '5'
$env:RAMP = '5s'
$env:DURATION = '10s'
$env:OUTAGE_VUS = '1'
$env:RECOVERY_VUS = '1'
py scripts/loadtest/run.py --output docs/evidence/loadtest-smoke --skip-connection-check
```

`--skip-connection-check` hanya untuk uji asap. Jangan dipakai untuk bukti P2, karena
syarat 50 koneksi tidak diukur. Hapus override sementara sebelum run normal.

### Skala Aggregator selama beban (P2.6)

```powershell
$env:API_URL = 'http://192.168.56.11:30080'
py scripts/loadtest/scale_during_load.py --output docs/evidence/m2-<tanggal>/scale
```

Setelah masa naik `RAMP` selesai, skrip mengubah `deployment/aggregator` menjadi 3, 5, lalu
2 replika, satu langkah setiap 40 s, sehingga ketiga langkah jatuh di dalam masa tahan 120 s.
Ubah dengan `--steps` dan `--pause`. Rencana yang langkah terakhirnya mulai setelah masa
tahan berakhir ditolak sebelum cluster diubah. Jumlah replika dari sebelum run dipulihkan di
akhir, juga bila run gagal.

`scale-steps.json` mencatat setiap langkah: jumlah replika, detik mulai, detik sampai semua
replika siap (`null` bila tidak siap sebelum langkah berikutnya), dan pod beserta node-nya.
Hasil k6 ada di `sustained.json` dan `sustained.txt`, dan threshold `system_error_rate<1%`
menggagalkan run bila galat di luar penolakan terkontrol mencapai 1%. Kriteria 2, yaitu
tidak ada HazardEvent ganda dan sumber tidak menerima permintaan berlipat, diperiksa
terpisah lewat Audit API dan log mock.

### Throughput 1 dan 3 Aggregator (P2.7)

```powershell
$env:API_URL = 'http://192.168.56.11:30080'
py scripts/loadtest/throughput_ratio.py --output docs/evidence/m2-<tanggal>/throughput
```

Semua VU memakai identitas `field-team`, sehingga `RATE_LIMIT_RPS` 100 per identitas akan
menahan setiap run di sekitar 100 per detik berapa pun jumlah Aggregator. Selama run, skrip
menaikkan `RATE_LIMIT_RPS` dan `RATE_LIMIT_BURST` Client API menjadi 100.000 lewat
`kubectl set env`, lalu memulihkan nilai sebelumnya. Variabel yang sebelumnya tidak diset
dihapus lagi. Nilai yang dipakai dan nilai yang dipulihkan dicatat di `ratio.json`.

Aggregator diubah ke 1 replika, ditunggu siap, diberi jeda 15 s, lalu `throughput.js`
dijalankan 60 s. Hal yang sama diulang dengan 3 replika. Throughput adalah jumlah respons
200 per detik (`successful_requests`). Aggregator tetap memakai batas CPU 1 core, jadi
Aggregator yang jenuh, bukan mesin. Ini bukan kapasitas maksimum cluster, dan hal ini
dinyatakan di laporan.

`throughput.js` memakai 150 VU. Jumlah ini sengaja di bawah slot Client API
(`MAX_CONCURRENT` 100 per instance, minimal 2 instance), supaya yang terukur adalah
Aggregator, bukan penolakan admission. Bila `controlled_429` di `ratio.json` tidak 0, turunkan
`VUS`. Skrip keluar dengan galat bila rasio di bawah 2,0 atau salah satu run mencapai 1%
galat. `ratio.json` tetap ditulis.

### Ganti versi Aggregator selama beban (P2.8)

```powershell
$env:API_URL = 'http://192.168.56.11:30080'
py scripts/loadtest/rolling_update.py --output docs/evidence/m2-<tanggal>/rolling `
  --image ghcr.io/wwzfwz/akuanaktehat-aggregator:<tag-baru>
```

Setelah masa naik selesai, skrip mengganti image container `aggregator` dengan `--image`,
menunggu `kubectl rollout status`, lalu mengembalikannya dengan `kubectl rollout undo`.
Rollback ikut diuji karena rancangan meminta rollback dicoba di P2.8. Kedua rollout harus
selesai di dalam masa tahan. Bawaannya 300 s, karena dua rollout tiga pod dengan
`maxSurge: 1` tidak muat di 120 s. Bila run berhenti sebelum rollback, image awal dipasang
lagi. Skrip menolak `--image` yang sama dengan image yang sedang berjalan.

`rollouts.json` mencatat setiap rollout: image, detik mulai, lama rollout, dan pod beserta
node, image, dan status terminating. `failures.json` mencatat jumlah permintaan yang gagal,
yaitu semua jawaban selain 200 dan 429 terkontrol, termasuk galat koneksi. Run lulus hanya
bila jumlahnya 0, lebih ketat dari threshold k6 yang 1%.

### k6 tanpa runner

Nyalakan broker token di terminal lain. Broker membaca secret dari `env/demo-clients.json`
dan hanya mendengar di `127.0.0.1:8099`. Hentikan dengan Ctrl+C, lalu jumlah login,
refresh, dan 429 dari Auth Service tercetak:

```powershell
py scripts/loadtest/token_broker.py --auth-url http://192.168.56.11:30080
```

Lalu, dari root repository:

```powershell
$env:API_URL = 'http://192.168.56.11:30080'
k6 run .\scripts\loadtest\sustained.js
```

`outage.js` juga membutuhkan `PVMBG_URL`, misalnya lewat
`kubectl port-forward svc/pvmbg-mock 18082:8082`.

### Metrik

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

- Verifikasi override, batas waktu, penghitung koneksi, dan broker tanpa cluster:

  ```powershell
  py -m unittest discover -s scripts/loadtest -p "test_*.py" -v
  ```

- Siapkan label metrik dan definisi denominator error rate.
- Simpan konfigurasi serta output mentah tersanitasi sebagai bukti.
