# P4.6: perbandingan dengan referensi batch buatan sendiri

Dataset referensi asisten baru dibagikan setelah tenggat. Sebelum itu, hasil pemrosesan aliran dibandingkan dengan referensi batch yang kami buat sendiri, yaitu `services/fire-processor/scripts/fire_reference.py`. Referensi ini tidak memakai kode fire-processor. Ia menerapkan seluruh `detection`, `update`, dan `retract` lebih dulu, lalu membentuk kebakaran dari keadaan akhir tanpa batas keterlambatan dan tanpa memperhatikan urutan kedatangan.

## Data dan cara

1. Seluruh Feed Satelit latihan disimpan dari offset 0 sampai 827.319, sebanyak 827.320 kejadian tanpa celah, pada 7 November 2026 sekitar pukul 13.10 UTC.
2. `go run ./cmd/fire-replay -in feed.sse -out fires.json` memutar berkas itu lewat engine, processor, dan store SQLite yang sama dengan layanan, tanpa Kafka.
3. `python scripts/fire_reference.py feed.sse reference.json` membangun referensi.
4. `python scripts/fire_compare.py --ours fires.json --reference reference.json` mencocokkan kebakaran berdasarkan `detection_keys`.

## Hasil

| Ukuran | Nilai |
| --- | --- |
| Deteksi yang ikut dihitung (bukan `l`, tidak ditarik) | 614.592 |
| Kebakaran referensi | 13.000 |
| Kebakaran kami `active` | 13.000 |
| Cocok persis (himpunan `detection_keys` sama) | 13.000 |
| Hanya di referensi atau hanya di kami | 0 |
| Kebakaran kami `shrunk` | 3. Kebakaran ini pernah aktif lalu tinggal satu deteksi; event-nya dipertahankan, bukan dihapus |
| Deteksi tunggal | 82.519 |
| Deteksi terlambat | 0. Batas 6 jam lebih besar dari keterlambatan terbesar di data, yaitu 306 menit |
| Waktu replay seluruh aliran di laptop | sekitar 85 detik. Angka ini juga menjadi perkiraan waktu membangun ulang state dari Kafka saat disk pemroses hilang |

## Temuan: titik pusat tidak deterministik

Dua replay dari berkas yang sama menghasilkan identitas kebakaran yang sama, tetapi 125 kebakaran berbeda di digit terakhir koordinat titik pusat. Penjumlahan float mengikuti urutan iterasi map Go yang acak, sehingga pembulatan 5 desimal kadang berbeda. Akibatnya, memproses ulang data yang sama bisa menaikkan versi HazardEvent tanpa perubahan arti. Kini anggota dijumlahkan dalam urutan kunci, dan dua replay menghasilkan berkas yang identik byte demi byte (SHA-256 sama). Tes `TestCentreDoesNotDependOnMemberOrder` menjaga perilaku ini.

## Selisih yang diperkirakan dengan referensi asisten

Hasil kami sama dengan referensi batch, jadi selisih dengan referensi asisten, bila ada, kemungkinan berasal dari tafsiran aturan, bukan dari pemrosesan aliran:

- kebakaran `shrunk`, `retracted`, dan `merged` yang tetap kami simpan sebagai event;
- radius bumi dan rumus jarak di ambang 1,0 km;
- cara menghitung titik pusat, yaitu rata-rata aritmetika atau berbobot FRP;
- tabel provinsi untuk `area_name`;
- perlakuan `update` yang mengubah confidence menjadi atau dari `l`.
