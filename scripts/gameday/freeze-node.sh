#!/bin/sh
# Freezes a node VM for a while and wakes it again, for P2.5. Run it on the laptop
# that hosts the VM, in Git Bash. VirtualBox pauses the whole VM, so every process on
# that node, the Aggregator leader included, stops without knowing it.
#   sh scripts/gameday/freeze-node.sh <vm-name> [seconds, default 30]
#   sh scripts/gameday/freeze-node.sh bnpb-node-b 30
set -eu

vm="${1:?usage: freeze-node.sh <vm-name> [seconds]}"
seconds="${2:-30}"
vbox="${VBOXMANAGE:-/c/Program Files/Oracle/VirtualBox/VBoxManage.exe}"

case "$seconds" in
  ''|*[!0-9]*) echo "seconds must be a whole number" >&2; exit 1 ;;
esac
if [ ! -x "$vbox" ]; then
  echo "VBoxManage not found; set VBOXMANAGE to its path" >&2
  exit 1
fi

# Resume even when the script is interrupted, so the node never stays frozen.
trap '"$vbox" controlvm "$vm" resume 2>/dev/null || true' EXIT

echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) pause $vm for ${seconds}s"
"$vbox" controlvm "$vm" pause
sleep "$seconds"
"$vbox" controlvm "$vm" resume
echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) resume $vm"
trap - EXIT
