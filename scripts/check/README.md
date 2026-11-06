# Pemeriksaan fondasi

`check.ps1` / `check.sh`: test bootstrap, `go test ./...`, dan `go vet ./...` pada delapan module service serta module `tools/field-cli`, masing-masing dengan `GOWORK=off`. Tidak memerlukan stack aktif.

`foundation_test.go`: suite integrasi terpisah, memakai Go standard library, HTTP lokal, dan Docker CLI. Jalankan setelah bootstrap serta `docker compose up -d --build --wait --wait-timeout 180`:

```text
go test ./scripts/check/foundation_test.go -v -count=1 -timeout=8m
```

Alternatif POSIX: `make smoke`. Gunakan konfigurasi bootstrap default (port 8080/8081/8082/8090, TTL access 60s, generator 10s). Suite memverifikasi readiness client-api terhadap query Aggregator yang sudah aktif.

Suite mengubah state simulasi PVMBG lalu memulihkannya, membuat tabel/topic uji unik lalu menghapusnya, dan stop/start atau restart PostgreSQL, Redis, Kafka, serta auth-service. Jalankan tanpa demo lain yang bersamaan. Tidak menghapus volume. Jika proses dihentikan paksa, cleanup mungkin tidak berjalan; periksa state simulasi dan fixture berprefix `foundation_smoke_` / `foundation-smoke-` sebelum mengulang.

Kredensial dibaca dari file lokal hasil bootstrap dan tidak dicetak. Test negatif JWT memakai private key lokal untuk membuat claim invalid dengan signature yang sah. Sesi login uji kedaluwarsa mengikuti TTL normal Redis. Hasil, cakupan, dan keterbatasan: [verifikasi fondasi](../../docs/evidence/foundation/README.md).

## Jalur ingest A

`make ingest-check` menjalankan test live berikut terhadap stack M2 dengan tiga shard:

```text
go test ./scripts/check/foundation_test.go ./scripts/check/ingest_test.go -run TestIngestPipeline -v -count=1 -timeout=5m
```

Test memakai mock asli, menyalakan schema v2 dan outage hang sementara, kemudian memulihkan state dan me-restart Aggregator. Hitungan data dijumlahkan dari ketiga shard lewat helper `sumShards` dan `rowsOnShards`, sedangkan status sumber dan posisi polling dibaca dari `pg-shard-1`, karena keduanya ditulis ke semua shard. Logika transaksi per shard diuji dengan unit test di `services/aggregator/internal/application/ingest`. Jangan jalankan bersamaan dengan demo atau test lain yang mengubah mock. [Hasil ingest M1](../../docs/evidence/ingest/README.md).

## Jalur query dan event

`make events-check` memeriksa relay, replay, dedup, DLQ, consumer independen, subscriber baru, serta outage/recovery Kafka. Pada M2, outage Kafka menahan ingest sampai broker kembali, karena semua tulisan lewat Kafka; test memeriksa ingest berlanjut dan outbox terkuras setelah broker pulih. `make query-check` memeriksa filter/cursor, pembatasan Media, raw/proyeksi, trace, drift skema, stale/recovery, expiry token nyata dan refresh CLI, serta rebuild notifier tanpa restart service lain.

PowerShell, setelah semua image tersedia:

```powershell
docker compose --profile demo up -d --build --wait --wait-timeout 180
$env:GOWORK='off'
go test ./scripts/check/foundation_test.go ./scripts/check/ingest_test.go ./scripts/check/events_test.go ./scripts/check/query_test.go ./scripts/check/large_events_test.go -v -count=1 -timeout=15m
py scripts/loadtest/run.py
```

Suite query menggunakan TTL bootstrap 60s dan menunggu 65s dalam satu sesi CLI. Jangan memperpendek TTL atau mengganti jam untuk bukti expiry alami. Suite juga stop/build/start notifier; sediakan akses Docker dan source lengkap.

`large_events_test.go` membuat fixture outbox administratif untuk menguji envelope 4 MiB melalui relay, broker, tiga consumer, dan API. Fixture 4 MiB ditambah satu byte harus tetap tersimpan sebagai penolakan, sedangkan event berikutnya tetap terkirim. Pengujian batas saat ingest, pagination byte, dan backlog 600 record berada dalam suite PostgreSQL. `py scripts/demo/demo.py verify all` juga memasukkan pengujian event besar; `make events-check` hanya menjalankan suite event dasarnya.

`make load-check` menjalankan runner Python/k6, mengukur 50 koneksi TCP selama minimal 60s, dan memulihkan konfigurasi PVMBG setelah pengujian. Detail metrik di [loadtest](../loadtest/README.md), hasil di [integrasi](../../docs/evidence/integration/README.md). Jalankan seluruh suite secara berurutan, tanpa demo lain yang mengubah state.

## Outage panjang dan bootstrap kosong

`long_outage.py` menjalankan skenario outage k6 dengan durasi default 600 detik dan recovery 90 detik. Selain metrik k6, runner merekam status simulasi, ketersediaan seismic, status basi volcanic, dan identitas container setiap fase. Pemeriksaan memastikan data kembali sehat tanpa restart container. Kredensial dibaca dari konfigurasi lokal dan tidak dicetak.

```powershell
$env:K6_BINARY = 'C:\lokasi-k6\k6.exe'
python scripts/check/long_outage.py --output docs/evidence/run-baru/long-outage
```

`clean_bootstrap.py` mengambil source dari commit HEAD ke direktori `.local/` baru, membangkitkan kredensial terpisah, lalu menjalankan project Compose dengan nama unik. Volume dan network project harus baru serta terpisah. Uji memeriksa bootstrap idempoten, migrasi bersih, seed masuk ke API, hak akses Media, serta distribusi ke ketiga consumer.

```powershell
python scripts/check/clean_bootstrap.py --output docs/evidence/run-baru/bootstrap
```

Runner menghentikan stack utama `bnpb-m1` sementara agar port dan sumber daya dapat dipakai secara berurutan. Setelah pengujian, hanya volume project uji yang dihapus; stack utama dinyalakan kembali dan identitas volume aslinya diperiksa. Salinan source beserta kredensial uji tetap berada pada `.local/` yang diabaikan Git. Uji ini memerlukan Docker Linux containers, Go, dan image/dependensi yang dapat dibangun; bukan simulasi host tanpa Docker atau tanpa cache image. Jangan jalankan bersamaan dengan regresi atau load test lain.

Kedua runner memerlukan direktori output baru agar hasil sebelumnya tidak tertimpa.
