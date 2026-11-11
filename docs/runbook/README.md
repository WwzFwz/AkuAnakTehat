# Runbook

Satu playbook untuk setiap alert di
[alerts.yaml](../../deploy/base/observability/prometheus/alerts.yaml). Alert yang menyala tampil di
panel "Alert yang menyala" pada dashboard Game Day (`bnpb-game-day`) dan di halaman `/alerts`
Prometheus.

| Prioritas | Arti |
| --- | --- |
| P1 | Tangani sekarang. Pengguna sudah terdampak |
| P2 | Tangani dalam beberapa menit. Satu kegagalan lagi bisa membuat pengguna terdampak |
| P3 | Lihat setelah latihan |

## Selama window pemulihan

P5.6 melarang intervensi apa pun selama window pemulihan. Di dalam window, playbook dipakai untuk
memastikan dan menjelaskan kegagalan saja: baca panel, catat jam, simpan correlation ID dan trace.
Langkah di bagian "Setelah window" hanya dijalankan di luar window, saat latihan, atau setelah game
day selesai.

Saat latihan, satu orang menjadi incident commander yang membaca dashboard dan memutuskan, satu
lagi menjadi operasional yang menjalankan perintah dan mencatat. Peran bergantian di setiap latihan.

Setelah alert P1 atau P2, atau setelah game day, tulis post-mortem dari
[post-mortem-template.md](post-mortem-template.md).

## Perintah yang sering dipakai

```sh
kubectl config set-context --current --namespace sistem-informasi-kebencanaan-bnpb
kubectl get nodes
kubectl get pods -o wide
kubectl port-forward svc/prometheus 9090
kubectl logs -l app.kubernetes.io/name=<layanan> --since=15m --prefix | grep <correlation_id>
```

Rute ops Client API memakai token klien `bnpb-ops`, yang punya scope `ops:failed:read` dan
`ops:failed:write`. Token berlaku 60 detik, jadi minta ulang bila jawabannya 401:

```sh
API=http://<alamat-node>:30080
OPS_TOKEN=$(curl -s -d grant_type=client_credentials -d client_id=bnpb-ops \
  -d client_secret="$OPS_SECRET" "$API/oauth/token" \
  | python -c 'import json,sys; print(json.load(sys.stdin)["access_token"])')
```

Trace dicari di Jaeger (`http://<alamat-node>:30686`) dengan tag `bnpb.correlation_id=<id>`. Log
pod yang sudah dihapus tidak bisa dibaca lagi, jadi simpan log saat alert masih menyala.

## Daftar

| Alert | Prioritas | Playbook |
| --- | --- | --- |
| CriticalAlertBudgetBurning | P1 | [CriticalAlertBudgetBurning.md](CriticalAlertBudgetBurning.md) |
| CriticalAlertsSlow | P1 | [CriticalAlertsSlow.md](CriticalAlertsSlow.md) |
| ShardUnavailable | P1 | [ShardUnavailable.md](ShardUnavailable.md) |
| PollLeaderMissing | P1 | [PollLeaderMissing.md](PollLeaderMissing.md) |
| AlertsUnconfirmed | P2 | [AlertsUnconfirmed.md](AlertsUnconfirmed.md) |
| NoAlertListener | P2 | [NoAlertListener.md](NoAlertListener.md) |
| ShardSingleCopy | P2 | [ShardSingleCopy.md](ShardSingleCopy.md) |
| PollLeaderDuplicated | P2 | [PollLeaderDuplicated.md](PollLeaderDuplicated.md) |
| UnprocessedMessagesRetrying | P2 | [UnprocessedMessagesRetrying.md](UnprocessedMessagesRetrying.md) |
| SensorBreakerOpen | P2 | [SensorBreakerOpen.md](SensorBreakerOpen.md) |
| UnprocessedMessagesParked | P3 | [UnprocessedMessagesParked.md](UnprocessedMessagesParked.md) |
| ScrapeTargetDown | P3 | [ScrapeTargetDown.md](ScrapeTargetDown.md) |
