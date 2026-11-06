"""Writes the three PostgreSQL shard manifests from one template.

Each shard is pinned to two named nodes so that every node holds exactly two of the
three shards. Without the pin the scheduler may put all six pods on two nodes, and
then one node would hold every shard.
"""
import pathlib
import sys

PLACEMENT = {1: ("a", "b"), 2: ("b", "c"), 3: ("c", "a")}

TEMPLATE = """# Generated from scripts/cluster/render-shards.py; edit the template, not this file.
apiVersion: v1
kind: Service
metadata:
  name: pg-shard-{n}
  labels: {{ app.kubernetes.io/name: pg-shard, bnpb.io/shard: shard-{n} }}
spec:
  selector: {{ cluster-name: pg-shard-{n}, patroni-role: master }}
  ports:
    - {{ name: postgres, port: 5432 }}
---
apiVersion: v1
kind: Service
metadata:
  name: pg-shard-{n}-replica
  labels: {{ app.kubernetes.io/name: pg-shard, bnpb.io/shard: shard-{n} }}
spec:
  selector: {{ cluster-name: pg-shard-{n}, patroni-role: replica }}
  ports:
    - {{ name: postgres, port: 5432 }}
---
apiVersion: v1
kind: Service
metadata:
  name: pg-shard-{n}-members
  labels: {{ app.kubernetes.io/name: pg-shard, bnpb.io/shard: shard-{n} }}
spec:
  clusterIP: None
  publishNotReadyAddresses: true
  selector: {{ cluster-name: pg-shard-{n} }}
  ports:
    - {{ name: postgres, port: 5432 }}
    - {{ name: patroni, port: 8008 }}
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: pg-shard-{n}
spec:
  maxUnavailable: 1
  selector:
    matchLabels: {{ cluster-name: pg-shard-{n} }}
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: pg-shard-{n}
spec:
  serviceName: pg-shard-{n}-members
  replicas: 2
  podManagementPolicy: Parallel
  selector:
    matchLabels: {{ cluster-name: pg-shard-{n} }}
  template:
    metadata:
      labels:
        application: spilo
        cluster-name: pg-shard-{n}
        app.kubernetes.io/name: pg-shard
        bnpb.io/shard: shard-{n}
        role: store
    spec:
      serviceAccountName: patroni
      priorityClassName: bnpb-alert-path
      terminationGracePeriodSeconds: 30
      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
              - matchExpressions:
                  - {{ key: bnpb.io/node, operator: In, values: [{first}, {second}] }}
        podAntiAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            - topologyKey: kubernetes.io/hostname
              labelSelector:
                matchLabels: {{ cluster-name: pg-shard-{n} }}
      containers:
        - name: postgres
          image: ghcr.io/zalando/spilo-16:3.3-p3
          ports:
            - {{ name: postgres, containerPort: 5432 }}
            - {{ name: patroni, containerPort: 8008 }}
          envFrom:
            - configMapRef: {{ name: patroni-config }}
          env:
            - {{ name: SCOPE, value: pg-shard-{n} }}
            - name: POD_IP
              valueFrom: {{ fieldRef: {{ fieldPath: status.podIP }} }}
            - name: POD_NAMESPACE
              valueFrom: {{ fieldRef: {{ fieldPath: metadata.namespace }} }}
            - name: PGPASSWORD_SUPERUSER
              valueFrom: {{ secretKeyRef: {{ name: postgres-superuser, key: PGPASSWORD_SUPERUSER }} }}
            - name: PGPASSWORD_STANDBY
              valueFrom: {{ secretKeyRef: {{ name: postgres-superuser, key: PGPASSWORD_STANDBY }} }}
          readinessProbe:
            httpGet: {{ path: /readiness, port: patroni }}
            periodSeconds: 5
            failureThreshold: 3
          livenessProbe:
            httpGet: {{ path: /liveness, port: patroni }}
            initialDelaySeconds: 60
            periodSeconds: 10
            failureThreshold: 6
          startupProbe:
            httpGet: {{ path: /liveness, port: patroni }}
            periodSeconds: 5
            failureThreshold: 60
          resources:
            requests: {{ memory: 512Mi, cpu: 250m }}
            limits: {{ memory: 1Gi }}
          volumeMounts:
            - {{ name: data, mountPath: /home/postgres/pgdata }}
  volumeClaimTemplates:
    - metadata:
        name: data
        labels: {{ bnpb.io/shard: shard-{n} }}
      spec:
        accessModes: [ReadWriteOnce]
        storageClassName: local-path
        resources:
          requests: {{ storage: 5Gi }}
"""


def parse_placement(text: str) -> dict:
    """Reads a placement such as "1=a,b 2=b,c 3=c,a"."""
    placement = {}
    for item in text.split():
        shard, nodes = item.split("=")
        first, second = nodes.split(",")
        placement[int(shard)] = (first, second)
    return placement


def main(target: pathlib.Path, placement: dict) -> None:
    for n, (first, second) in sorted(placement.items()):
        if first == second:
            raise SystemExit(f"shard {n} must use two different nodes")
        (target / f"shard-{n}.yaml").write_text(TEMPLATE.format(n=n, first=first, second=second))


if __name__ == "__main__":
    out = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else pathlib.Path("deploy/base/stores/postgres")
    main(out, parse_placement(sys.argv[2]) if len(sys.argv) > 2 else PLACEMENT)
