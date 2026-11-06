<#
Creates the three Ubuntu Server VMs of the demo cluster with VirtualBox unattended
install. Each VM gets a NAT adapter for the internet and a host-only adapter with a
fixed address, so the nodes and the host reach each other on 192.168.56.0/24.

Run from the repository root in Windows PowerShell:
  powershell -NoProfile -File scripts/cluster/create-vms.ps1 -Iso C:\Users\ASUS\VMs\iso\ubuntu-24.04.5-live-server-amd64.iso

The login password is generated once and stored in env/vm.env, which Git ignores.
Turn Hyper-V off first (bcdedit /set hypervisorlaunchtype off, then reboot): under
Hyper-V, VirtualBox falls back to a much slower execution engine.
#>
param(
    [Parameter(Mandatory = $true)][string]$Iso,
    [string]$BaseFolder = "$env:USERPROFILE\VMs",
    [string]$HostOnlyAdapter = "VirtualBox Host-Only Ethernet Adapter",
    [int]$DiskMb = 30720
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

function New-NodeVm($node, $password) {
    $existing = & $vbox list vms | Select-String -SimpleMatch "`"$($node.Name)`""
    if ($existing) {
        Write-Host "$($node.Name) already exists; leaving it unchanged"
        return
    }
    $disk = Join-Path $BaseFolder "$($node.Name)\$($node.Name).vdi"
    Invoke-VBox createvm --name $node.Name --ostype Ubuntu_64 --register --basefolder $BaseFolder
    Invoke-VBox modifyvm $node.Name --memory $node.MemoryMb --cpus $node.Cpus --ioapic on --rtc-use-utc on `
        --nic1 nat --nic2 hostonly --host-only-adapter2 $HostOnlyAdapter --graphicscontroller vmsvga
    Invoke-VBox createmedium disk --filename $disk --size $DiskMb --format VDI
    Invoke-VBox storagectl $node.Name --name SATA --add sata --controller IntelAhci
    Invoke-VBox storageattach $node.Name --storagectl SATA --port 0 --device 0 --type hdd --medium $disk
    $netplan = "network: {version: 2, ethernets: {enp0s8: {addresses: [$($node.Address)/24]}}}"
    $postInstall = "echo '$netplan' > /target/etc/netplan/60-bnpb-hostonly.yaml && chmod 600 /target/etc/netplan/60-bnpb-hostonly.yaml"
    Invoke-VBox unattended install $node.Name --iso=$Iso --user=bnpb --password=$password --full-user-name=BNPB `
        --hostname="$($node.Host).bnpb.local" --time-zone=UTC --locale=en_US --country=ID `
        --post-install-command=$postInstall --start-vm=headless
    Write-Host "$($node.Name) is installing; it will be reachable at $($node.Address) after the first reboot"
}

if (-not (Test-Path $vbox)) { throw "VirtualBox is not installed at $vbox" }
if (-not (Test-Path $Iso)) { throw "ISO not found: $Iso" }
$password = Get-VmPassword
foreach ($node in $nodes) { New-NodeVm $node $password }
Write-Host "Next: copy scripts/cluster to node-a and run install-k3s.sh there (login is in env/vm.env)."
