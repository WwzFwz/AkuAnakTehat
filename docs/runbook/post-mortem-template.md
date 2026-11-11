# Post-mortem: <judul singkat kejadian>

Salin file ini ke `docs/evidence/m2-<tanggal>/post-mortem-<nama>.md`, lalu isi setiap bagian.

Post-mortem ini tidak mencari siapa yang salah. Tulis apa yang dilakukan sistem dan orang, apa
yang mereka ketahui saat itu, dan kenapa langkah itu masuk akal waktu itu. Pertanyaannya adalah
bagian mana dari sistem atau proses yang membuat kejadian ini mungkin, bukan siapa yang lalai.

| | |
| --- | --- |
| Tanggal | |
| Jenis | game day / latihan / insiden saat uji |
| Window pemulihan | jam mulai sampai jam selesai, WIB |
| Incident commander | |
| Operasional | |
| Alert yang menyala | nama alert dan prioritasnya |

## Ringkasan

Dua atau tiga kalimat: apa yang rusak, berapa lama, dan apakah sistem pulih sendiri.

## Deteksi

Bagaimana kejadian pertama kali diketahui: alert apa, panel apa, atau laporan dari klien. Tulis jam
kejadian mulai dan jam pertama kali terdeteksi. Bila tidak ada alert yang menyala, tulis juga
kenapa.

## Dampak

- Pengguna yang terdampak: Tim Lapangan, BNPB Internal Ops, Media, Pemda.
- Yang mereka alami: jawaban partial, data basi, 429, peringatan terlambat, dan sebagainya.
- Angka: berapa permintaan, peringatan, atau pesan yang terdampak, dan berapa lama.
- Data hilang: ya atau tidak, beserta buktinya.

## Pemakaian error budget jalur peringatan

| | Nilai |
| --- | --- |
| Peringatan kritis selama window | |
| Tiba dalam 5 detik | |
| Terlambat | |
| Tanpa tanda terima di akhir | |
| Budget terpakai (terlambat dibagi 1% total) | |

Sumbernya panel SLO di dashboard Game Day, `GET /alerts` Notifier, dan `receipts.jsonl` field-cli.

## Urutan kejadian

Semua jam dalam WIB. Setiap baris menyebut buktinya: panel, trace, log ber-correlation ID, atau
keluaran perintah.

| Jam | Kejadian | Bukti |
| --- | --- | --- |
| | | |

## Akar masalah

Mulai dari gejala, lalu tanyakan "kenapa" sampai tiba di bagian sistem atau proses yang bisa
diubah. Biasanya cukup lima kali.

1. Kenapa ...?
2. Kenapa ...?
3. Kenapa ...?
4. Kenapa ...?
5. Kenapa ...?

## Mitigasi

Apa yang menghentikan dampak saat itu. Selama window pemulihan, mitigasi hanya boleh datang dari
sistem sendiri (failover, breaker, retry). Tulis mekanisme mana yang bekerja dan berapa lama.

## Perbaikan

Perubahan permanen agar kejadian yang sama tidak terulang atau dampaknya lebih kecil. Sebutkan
commit atau PR bila sudah dibuat, beserta bukti pengujian ulangnya.

## Tindak lanjut

| Tindakan | Pemilik | Tenggat | Status |
| --- | --- | --- | --- |
| | | | |

## Yang berjalan baik

Mekanisme, panel, atau playbook yang membantu, supaya tetap dipertahankan.
