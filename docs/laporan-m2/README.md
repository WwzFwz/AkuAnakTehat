# Laporan M2 AkuAnakTehat

Sumber LaTeX modular untuk laporan Milestone 2, beserta diagram PlantUML. Nama keluaran pengumpulan adalah `IF4031_M2_AkuAnakTehat.pdf`.

## Membangun

Alatnya sama dengan laporan M1, yaitu Tectonic untuk LaTeX serta Java, PlantUML, dan PyMuPDF untuk diagram. Jalankan `scripts/bootstrap-tools.ps1` sekali bila folder `.local/report-tools` belum ada.

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File docs/laporan-m2/scripts/build.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File docs/laporan-m2/scripts/build.ps1 -Diagrams
```

Opsi `-Diagrams` merender ulang semua `diagrams/*.puml` ke `assets/figures` sebelum membangun PDF. Bila alat berada di checkout lain, arahkan dengan `TECTONIC_BINARY` dan `PLANTUML_JAR`.

## Peta file

| File | Isi |
| --- | --- |
| `main.tex` | Urutan bagian |
| `preamble.tex` | Gaya, warna, tabel, dan macro |
| `metadata.tex` | Identitas, tanggal, dan revisi kode yang dirujuk tautan |
| `sections/00` sampai `08` | Bagian umum: sampul, kontribusi, deskripsi, arsitektur, deployment dan topologi, teknologi dan asumsi, perubahan dari M1, cara menjalankan, dan observabilitas |
| `sections/09` sampai `13` | P1 sampai P5, masing-masing dengan subbagian yang sama |
| `sections/14` sampai `16` | Bonus, verifikasi dan batasan, serta deklarasi AI |
| `appendices/` | Matriks kriteria dan indeks bukti |
| `diagrams/` | Sumber PlantUML. Tema diambil dari laporan M1 |

## Susunan setiap problem

Setiap bab problem memakai subbagian yang sama supaya penilai bisa mencentang butir spesifikasi satu per satu.

1. Kotak ringkasan dengan `\ringkasan{...}`
2. Identifikasi masalah beserta istilah literaturnya
3. Rancangan dan mekanisme, dengan diagram bila membantu
4. Alternatif dan *trade-off*
5. Batasan yang disadari
6. Bukti per kriteria, dalam tabel kriteria, bukti, dan status
7. Jawaban butir "Di laporan", dinomori sama dengan spesifikasi

## Aturan penulisan

- Struktur dan kalimat harus jelas, dengan satu gagasan per kalimat.
- Kurangi tanda titik dua dan tanda pisah di dalam kalimat. Gunakan kata hubung seperti karena, sehingga, lalu, sedangkan, dan yaitu.
- Istilah yang lazim dalam bahasa Inggris tetap ditulis dalam bahasa Inggris dan dimiringkan dengan `\en{...}`, misalnya `\en{leader election}` dan `\en{watermark}`.
- Setiap klaim harus bisa ditelusuri. Rujuk kode dengan `\coderef{path}` atau `\codepath{path}`, dan rujuk bukti dengan `\bukti{path}` relatif terhadap `docs/evidence`.
- Bagian yang masih menunggu bukti atau keputusan ditandai `\pending{...}`. Cari `\pending` sebelum mengumpulkan, karena kotak ini harus sudah hilang semua.
- Sebelum dikumpulkan, ganti `\CodeRevision` di `metadata.tex` dari `main` menjadi `milestone-2`, supaya tautan menunjuk revisi yang dinilai.
