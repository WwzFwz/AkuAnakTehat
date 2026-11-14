<#
Creates the three Ubuntu Server VMs of the demo cluster with VirtualBox unattended
install. Each VM gets a NAT adapter for the internet and a cluster adapter with a
fixed address. By default the cluster adapter is host-only, so the nodes and the host
reach each other on 192.168.56.0/24 inside one laptop.

Run from the repository root in Windows PowerShell:
  powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso C:\Users\ASUS\VMs\iso\ubuntu-24.04.5-live-server-amd64.iso

-Only takes node letters separated by commas, for example -Only a or -Only a,b, so a
host with little free memory can install the nodes one at a time. -PublicKey adds an
OpenSSH public key to the bnpb user, so later steps can log in without the password.

Nodes spread over two laptops need a network both laptops join, such as a phone
hotspot. -Bridge bridges the cluster adapter to that network, and -Addresses gives
each node a fixed address there, outside the range the hotspot hands out by DHCP:
  ... -Only a,b -Bridge Wi-Fi -Addresses a=192.168.43.211,b=192.168.43.212
-Bridge takes a Windows connection name such as Wi-Fi or the device name VirtualBox
lists with VBoxManage list bridgedifs.

The login password is generated once and stored in env/vm.env, which Git ignores.
Turn Hyper-V off first if Windows allows it (bcdedit /set hypervisorlaunchtype off,
then reboot). Under Hyper-V, VirtualBox falls back to a slower execution engine.
#>
param(
    [Parameter(Mandatory = $true)][string]$Iso,
    [string]$Only = "a,b,c",
    [string]$BaseFolder = "$env:USERPROFILE\VMs",
    [string]$HostOnlyAdapter = "VirtualBox Host-Only Ethernet Adapter",
    [int]$DiskMb = 30720,
    [string]$PublicKey = "",
    [string]$Bridge = "",
    [string]$Addresses = "",
    [ValidateRange(8, 30)][int]$PrefixLength = 24
)

$ErrorActionPreference = "Stop"
$vbox = "C:\Program Files\Oracle\VirtualBox\VBoxManage.exe"
$nodes = @(
    @{ Name = "bnpb-node-a"; Host = "node-a"; Address = "192.168.56.11"; MemoryMb = 5120; Cpus = 4 },
    @{ Name = "bnpb-node-b"; Host = "node-b"; Address = "192.168.56.12"; MemoryMb = 3584; Cpus = 3 },
    @{ Name = "bnpb-node-c"; Host = "node-c"; Address = "192.168.56.13"; MemoryMb = 3584; Cpus = 3 }
)

function Invoke-VBox {
    & $vbox @args
    if ($LASTEXITCODE -ne 0) { throw "VBoxManage $($args[0]) failed with exit code $LASTEXITCODE" }
}

function Resolve-BridgeAdapter($name) {
    # VirtualBox names bridged adapters by device; a Windows connection name is mapped to it.
    $known = @(& $vbox list bridgedifs | Where-Object { $_ -like "Name:*" } | ForEach-Object { ($_ -replace "^Name:\s*", "").Trim() })
    if ($known -contains $name) { return $name }
    $adapter = Get-NetAdapter -Name $name -ErrorAction SilentlyContinue
    if ($adapter -and ($known -contains $adapter.InterfaceDescription)) { return $adapter.InterfaceDescription }
    throw "unknown bridge adapter '$name'; choose one of: $($known -join '; ')"
}

function Set-NodeAddresses($selected) {
    # Replaces the host-only addresses with the -Addresses map, which must cover every selected node.
    $map = @{}
    foreach ($pair in ($Addresses -split ",")) {
        $letter, $address = $pair.Trim() -split "=", 2
        $parsed = $null
        if ($address -notmatch "^(\d{1,3}\.){3}\d{1,3}$" -or -not [System.Net.IPAddress]::TryParse($address, [ref]$parsed)) {
            throw "-Addresses needs letter=IPv4 pairs; got '$pair'"
        }
        $map["node-" + $letter.Trim().ToLowerInvariant()] = $address
    }
    foreach ($node in $selected) {
        if (-not $map.ContainsKey($node.Host)) { throw "-Addresses has no address for $($node.Host)" }
        $node.Address = $map[$node.Host]
    }
}

function Get-VmPassword {
    $file = "env\vm.env"
    if (Test-Path $file) {
        return ((Get-Content $file | Where-Object { $_ -like "VM_PASSWORD=*" }) -replace "^VM_PASSWORD=", "")
    }
    $bytes = New-Object byte[] 18
    [System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
    $password = [Convert]::ToBase64String($bytes) -replace "[+/=]", "x"
    Set-Content -Path $file -Value "# Generated VM login. Do not commit.`nVM_USER=bnpb`nVM_PASSWORD=$password" -Encoding ascii
    return $password
}

# The post-install command runs inside VirtualBox's vboxpostinstall.sh, which subiquity
# starts inside the target system. ${MY_TARGET} is that script's root of the installed
# system and log_command_in_target its chroot helper, so the steps work in either mode.
# The template installs no SSH server, so the first step adds one. Double quotes are
# avoided because Windows PowerShell 5.1 mangles them in native arguments.
function Get-PostInstallCommand($node) {
    # The installer turns DHCP on for every interface. Both the host-only network and a
    # hotspot run a DHCP server, so DHCP is turned off there to keep one fixed address.
    # The default route stays on the NAT adapter, so no gateway is set here.
    $netplan = "network: {version: 2, ethernets: {enp0s8: {dhcp4: false, addresses: [$($node.Address)/$PrefixLength]}}}"
    $netplanFile = '${MY_TARGET}/etc/netplan/60-bnpb-cluster.yaml'
    $sudoers = '${MY_TARGET}/etc/sudoers.d/90-bnpb'
    $steps = @(
        "echo '$netplan' > $netplanFile && chmod 600 $netplanFile",
        # iptables on the host lets the Tester Agent partition scenario block node traffic.
        # The agent sees the host under /host, where the absolute alternatives link
        # /usr/sbin/iptables -> /etc/alternatives/iptables points into the container, so
        # the link is made relative to the nft binary beside it.
        'log_command_in_target env DEBIAN_FRONTEND=noninteractive apt-get install -y openssh-server iptables',
        'ln -sfn iptables-nft ${MY_TARGET}/usr/sbin/iptables',
        "echo 'bnpb ALL=(ALL) NOPASSWD:ALL' > $sudoers && chmod 440 $sudoers"
    )
    if ($PublicKey) { $steps += Get-AuthorizedKeyStep }
    return $steps -join "; "
}

function Get-AuthorizedKeyStep {
    # Keeps the key in a root-owned file, so it does not depend on the uid cloud-init
    # later gives the bnpb user.
    if (-not (Test-Path $PublicKey)) { throw "public key not found: $PublicKey" }
    $key = (Get-Content $PublicKey -Raw).Trim()
    if ($key -notmatch "^ssh-(ed25519|rsa) [A-Za-z0-9+/=]+( [\w.@-]+)?$") { throw "not a single OpenSSH public key: $PublicKey" }
    $keys = '${MY_TARGET}/etc/ssh/authorized_keys'
    $config = '${MY_TARGET}/etc/ssh/sshd_config.d/60-bnpb-keys.conf'
    return "mkdir -p $keys `${MY_TARGET}/etc/ssh/sshd_config.d && echo '$key' > $keys/bnpb && chmod 644 $keys/bnpb" +
        " && echo 'AuthorizedKeysFile .ssh/authorized_keys /etc/ssh/authorized_keys/%u' > $config"
}

function New-NodeVm($node, $password) {
    $existing = & $vbox list vms | Select-String -SimpleMatch "`"$($node.Name)`""
    if ($existing) {
        Write-Host "$($node.Name) already exists; leaving it unchanged"
        return
    }
    $disk = Join-Path $BaseFolder "$($node.Name)\$($node.Name).vdi"
    Invoke-VBox createvm --name $node.Name --ostype Ubuntu_64 --register --basefolder $BaseFolder
    Invoke-VBox modifyvm $node.Name --memory $node.MemoryMb --cpus $node.Cpus --ioapic on --rtc-use-utc on `
        --nic1 nat @clusterNic --graphicscontroller vmsvga
    Invoke-VBox createmedium disk --filename $disk --size $DiskMb --format VDI
    Invoke-VBox storagectl $node.Name --name SATA --add sata --controller IntelAhci
    Invoke-VBox storageattach $node.Name --storagectl SATA --port 0 --device 0 --type hdd --medium $disk
    $postInstall = Get-PostInstallCommand $node
    Invoke-VBox unattended install $node.Name --iso=$Iso --user=bnpb --password=$password --full-user-name=BNPB `
        --hostname="$($node.Host).bnpb.local" --time-zone=UTC --locale=en_US --country=ID `
        --post-install-command=$postInstall --start-vm=headless
    Write-Host "$($node.Name) is installing; it will be reachable at $($node.Address) after the first reboot"
}

if (-not (Test-Path $vbox)) { throw "VirtualBox is not installed at $vbox" }
if (-not (Test-Path $Iso)) { throw "ISO not found: $Iso" }
$wanted = $Only -split "," | ForEach-Object { "node-" + $_.Trim().ToLowerInvariant() }
$selected = @($nodes | Where-Object { $wanted -contains $_.Host })
if ($selected.Count -ne $wanted.Count) { throw "-Only accepts the letters a, b, and c; got '$Only'" }
if ($Bridge) {
    $clusterNic = @("--nic2", "bridged", "--bridge-adapter2", (Resolve-BridgeAdapter $Bridge))
    Set-NodeAddresses $selected
} elseif ($Addresses) {
    throw "-Addresses only applies with -Bridge; host-only nodes use 192.168.56.11 to .13"
} else {
    $clusterNic = @("--nic2", "hostonly", "--host-only-adapter2", $HostOnlyAdapter)
}
$password = Get-VmPassword
foreach ($node in $selected) { New-NodeVm $node $password }
Write-Host "Next: copy scripts/cluster to node-a and run install-k3s.sh there (login is in env/vm.env)."
