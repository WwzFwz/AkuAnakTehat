#!/bin/sh
# Joins a worker to the cluster. Run on the new node as root:
#   sudo sh join-node.sh <node-a IP> <join token> <this node IP> <b|c|d>
# The letter becomes the bnpb.io/node label that shard placement uses. A node whose
# disk was wiped joins the same way; it gets a new identity, so remove the old Node
# object first with: kubectl delete node <old name>.
set -eu

server_ip="${1:?usage: join-node.sh <server-ip> <token> <node-ip> <letter>}"
token="${2:?missing join token}"
node_ip="${3:?missing this node IP}"
letter="${4:?missing node letter}"
k3s_version="${K3S_VERSION:-v1.31.6+k3s1}"
flannel_iface="${FLANNEL_IFACE:-enp0s8}"

case "$letter" in
  [a-z]) ;;
  *) echo "node letter must be one lowercase letter" >&2; exit 1 ;;
esac

curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION="$k3s_version" K3S_URL="https://$server_ip:6443" K3S_TOKEN="$token" sh -s - agent \
  --node-ip "$node_ip" \
  --flannel-iface "$flannel_iface" \
  --node-label "bnpb.io/node=$letter" \
  --kubelet-arg node-status-update-frequency=4s
