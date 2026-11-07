#!/bin/sh
# Installs the k3s control plane on Node A. Run on node-a as root:
#   sudo sh install-k3s.sh 192.168.56.11
# The node also runs workloads. Faster node failure detection keeps Services from
# routing to a dead node for long: the controller marks a silent node NotReady after
# 16 s, and pods without their own toleration leave after another 15 s.
set -eu

node_ip="${1:?usage: install-k3s.sh <node-a host-only IP>}"
k3s_version="${K3S_VERSION:-v1.31.6+k3s1}"
flannel_iface="${FLANNEL_IFACE:-enp0s8}"

curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION="$k3s_version" sh -s - server \
  --node-ip "$node_ip" \
  --advertise-address "$node_ip" \
  --flannel-iface "$flannel_iface" \
  --disable traefik \
  --disable servicelb \
  --node-label bnpb.io/node=a \
  --write-kubeconfig-mode 0644 \
  --kubelet-arg node-status-update-frequency=4s \
  --kube-controller-manager-arg node-monitor-period=2s \
  --kube-controller-manager-arg node-monitor-grace-period=16s \
  --kube-apiserver-arg default-not-ready-toleration-seconds=15 \
  --kube-apiserver-arg default-unreachable-toleration-seconds=15

echo "Join token (pass it to join-node.sh on node-b and node-c):"
cat /var/lib/rancher/k3s/server/node-token
echo "Kubeconfig: /etc/rancher/k3s/k3s.yaml (replace 127.0.0.1 with $node_ip when copying it to the host)"
