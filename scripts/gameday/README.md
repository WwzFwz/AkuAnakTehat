# gameday

Skrip untuk latihan Tester Agent, game day, dan pengumpulan bukti di cluster. Semua skrip memakai `kubectl` yang sudah mengarah ke cluster, dan namespace bawaannya `sistem-informasi-kebencanaan-bnpb` yang bisa diganti lewat `KUBE_NAMESPACE`.

| Skrip | Untuk | Pemakaian |
| --- | --- | --- |
| `practice.sh` | Menjalankan satu skenario latihan Tester Agent dan menyimpan pod sebelum dan sesudah, keluaran agen, serta log agen | `sh scripts/gameday/practice.sh kill-store docs/evidence/m2-<tanggal>/practice` |
| `freeze-node.sh` | Membekukan VM node selama beberapa detik lalu membangunkannya (P2.5). Dijalankan di laptop tempat VM itu berada | `sh scripts/gameday/freeze-node.sh bnpb-node-b 30` |
| `find-correlation.sh` | Mencari satu correlation ID di log semua pod dan mengurutkannya menurut waktu (P5.7) | `sh scripts/gameday/find-correlation.sh <correlation-id> 30m` |
| `report_distribution.py` | Menghitung HazardEvent per shard dan bagian data yang dipegang tiap node (P1.1, P1.2). Keluar dengan galat bila ada node yang memegang semua data | `py scripts/gameday/report_distribution.py --output docs/evidence/m2-<tanggal>/distribution.json` |
| `reconcile_alerts.py` | Membandingkan peringatan kritis di Notifier dengan tanda terima, lalu menghitung waktu sampai tanda terima pertama terhadap SLO 5 detik (P5.1, P5.8). Keluar dengan galat bila ada peringatan kritis tanpa tanda terima | Buka `kubectl -n sistem-informasi-kebencanaan-bnpb port-forward svc/notifier 18092:8092`, lalu `py scripts/gameday/reconcile_alerts.py --receipts receipts.jsonl --output docs/evidence/m2-<tanggal>/alerts.json` |
| `reset.sh` | Mengembalikan titik awal latihan: manifest dan ConfigMap diterapkan ulang dengan `deploy.sh`, Aggregator 3 replika, Sensor Pantai menyala, dan PVMBG Mock kembali normal | `sh scripts/gameday/reset.sh` |

Berkas `receipts.jsonl` ditulis oleh `field-cli alerts --receipts-file receipts.jsonl` yang dijalankan selama game day.

`reset.sh` tidak menghapus data yang tersimpan. Mengosongkan HazardEvent, topik mentah, atau state fire-processor sebelum sesi ujian feed adalah langkah terpisah yang harus disengaja, karena tidak bisa dibatalkan.

Log pod yang sudah dihapus tidak bisa dicari oleh `find-correlation.sh`, dan hal ini dinyatakan sebagai batasan di laporan.

Tes skrip Python dijalankan dari root repository dengan `py -m unittest scripts.gameday.test_reconcile_alerts scripts.gameday.test_report_distribution`.
