<#
.SYNOPSIS
    Tests a Windows-to-Android USB Relay session switching to Android USB tethering and back.

.DESCRIPTION
    This hardware probe expects USB Relay to be running with one authorized USB phone
    in its charging plus ADB mode. It temporarily exits USB Relay, then restarts the
    same executable after restoring the phone's USB functions.

.PARAMETER Cellular
    Temporarily enables mobile data and disables Wi-Fi for the Internet probe.
    A short HTTPS request uses the phone's connection. Both settings are restored.
#>
[CmdletBinding()]
param([switch]$Cellular)

$ErrorActionPreference = 'Stop'
$adbPath = (Get-Command adb.exe).Source
$desktop = @(Get-Process -Name UsbRelay)
if ($desktop.Count -ne 1) {
    throw 'Start one USB Relay desktop instance before running the probe.'
}

function Read-Phone($arguments) {
    $result = & $adbPath -d @arguments 2>$null
    if ($LASTEXITCODE -eq 0) { ($result | Out-String).Trim() }
}

function Get-UsbNetwork {
    [System.Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces() |
        Where-Object {
            $_.OperationalStatus -eq 'Up' -and
            $_.Description -match 'RNDIS|Remote NDIS|CDC.NCM|USB.*Ethernet'
        }
}

$deviceSerial = Read-Phone @('get-serialno')
if ($deviceSerial -notmatch '^[A-Za-z0-9._:-]+$' -or
    (Read-Phone @('shell', 'getprop', 'sys.usb.state')) -ne 'adb' -or @(Get-UsbNetwork).Count) {
    throw 'Connect one authorized USB phone in charging mode with no USB tethering active.'
}

$activePackage = @('dev.usbreverse.lab', 'io.github.enesoglu.usbrelay') | Where-Object {
    (Read-Phone @('shell', 'content', 'query', '--uri', "content://$_.diagnostics/status")) -match '\bstate=connected\b'
} | Select-Object -First 1
if (-not $activePackage) { throw 'Wait for USB Relay to connect to the phone first.' }

if ($Cellular) {
    $originalWifi = Read-Phone @('shell', 'settings', 'get', 'global', 'wifi_on')
    $originalData = Read-Phone @('shell', 'settings', 'get', 'global', 'mobile_data')
    if ($originalWifi -notmatch '^[01]$' -or $originalData -notmatch '^[01]$') {
        throw 'Could not read the original Wi-Fi and mobile data settings.'
    }
}

$appPath = $desktop[0].Path
$wasVisible = $desktop[0].MainWindowHandle -ne 0
$usbSwitched = $false
$radiosChanged = $false
$restoredRadios = $null
$restoredUsb = $false
$restoreSeconds = $null
$restoreVpn = $false
$vpnSeconds = $null
$sharingSeconds = $null
$httpsViaUsb = $false
$cellularUpstream = $null

try {
    Start-Process -FilePath $appPath -ArgumentList '--exit', '--wait' -WindowStyle Hidden -Wait
    if (-not $desktop[0].WaitForExit(12000)) { throw 'USB Relay did not stop.' }
    if ((Read-Phone @('get-serialno')) -ne $deviceSerial) { throw 'The original phone disconnected.' }

    $usbSwitched = $true
    $timer = [Diagnostics.Stopwatch]::StartNew()
    # USB re-enumeration can interrupt this command. Verify the applied function afterward.
    $null = & $adbPath -d shell svc usb setFunctions rndis 2>&1
    do {
        $state = Read-Phone @('shell', 'getprop', 'sys.usb.state')
        if ($state -eq 'rndis,adb' -and (Read-Phone @('get-serialno')) -eq $deviceSerial) {
            $sharingSeconds = [Math]::Round($timer.Elapsed.TotalSeconds, 2)
            break
        }
        Start-Sleep -Milliseconds 350
    } while ($timer.Elapsed.TotalSeconds -lt 20)

    if ($null -eq $sharingSeconds) { throw 'RNDIS and ADB did not become available together.' }

    if ($Cellular) {
        $radiosChanged = $true
        if ($originalData -eq '0') { $null = & $adbPath -d shell svc data enable 2>&1 }
        if ($originalWifi -eq '1') { $null = & $adbPath -d shell svc wifi disable 2>&1 }
    }

    $timer.Restart()
    do {
        if ($Cellular) {
            $tetherStatus = Read-Phone @('shell', 'dumpsys', 'tethering')
            $cellularUpstream = (Read-Phone @('shell', 'settings', 'get', 'global', 'wifi_on')) -eq '0' -and
                $tetherStatus -match '(?im)^\s*Current upstream[^\r\n]*(?:rmnet|ccmni|wwan|pdp)'
            if (-not $cellularUpstream) {
                Start-Sleep -Milliseconds 500
                continue
            }
        }

        foreach ($network in @(Get-UsbNetwork)) {
            $ip = $network.GetIPProperties()
            $gateway = $ip.GatewayAddresses | Where-Object { $_.Address.AddressFamily -eq 'InterNetwork' } | Select-Object -First 1
            $source = $ip.UnicastAddresses | Where-Object {
                $_.Address.AddressFamily -eq 'InterNetwork' -and $_.Address.ToString() -notlike '169.254.*'
            } | Select-Object -First 1
            if (-not $gateway -or -not $source) { continue }

            $response = & curl.exe --ipv4 --noproxy '*' --interface ($source.Address.ToString()) --max-time 4 --silent --output NUL --write-out '%{http_code}' 'https://connectivitycheck.gstatic.com/generate_204'
            $httpsViaUsb = $LASTEXITCODE -eq 0 -and $response -eq '204'
            break
        }
        if (-not $httpsViaUsb) { Start-Sleep -Milliseconds 500 }
    } while (-not $httpsViaUsb -and $timer.Elapsed.TotalSeconds -lt 16)
}
finally {
    if ($radiosChanged -and (Read-Phone @('get-serialno')) -eq $deviceSerial) {
        if ($originalData -eq '0') { $null = & $adbPath -d shell svc data disable 2>&1 }
        if ($originalWifi -eq '1') { $null = & $adbPath -d shell svc wifi enable 2>&1 }
        $restoredRadios = (Read-Phone @('shell', 'settings', 'get', 'global', 'mobile_data')) -eq $originalData -and
            (Read-Phone @('shell', 'settings', 'get', 'global', 'wifi_on')) -eq $originalWifi
    }

    if ($usbSwitched) {
        $timer = [Diagnostics.Stopwatch]::StartNew()
        $restoreSent = $false
        do {
            if ((Read-Phone @('get-serialno')) -eq $deviceSerial) {
                $state = Read-Phone @('shell', 'getprop', 'sys.usb.state')
                if ($state -eq 'adb' -and -not @(Get-UsbNetwork).Count) {
                    $restoredUsb = $true
                    $restoreSeconds = [Math]::Round($timer.Elapsed.TotalSeconds, 2)
                    break
                }
                if (-not $restoreSent -and $state -match '(^|,)rndis(,|$)') {
                    $null = & $adbPath -d shell svc usb setFunctions 2>&1
                    $restoreSent = $true
                }
            }
            Start-Sleep -Milliseconds 350
        } while ($timer.Elapsed.TotalSeconds -lt 20)
    }

    if (-not (Get-Process -Name UsbRelay -ErrorAction SilentlyContinue)) {
        if ($wasVisible) { Start-Process -FilePath $appPath }
        else { Start-Process -FilePath $appPath -ArgumentList '--background' -WindowStyle Hidden }
    }
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $restoreVpn = (Read-Phone @('shell', 'content', 'query', '--uri', "content://$activePackage.diagnostics/status")) -match '\bstate=connected\b'
        if ($restoreVpn) {
            $vpnSeconds = [Math]::Round($timer.Elapsed.TotalSeconds, 2)
            break
        }
        Start-Sleep -Milliseconds 500
    } while ($timer.Elapsed.TotalSeconds -lt 24)

    [pscustomobject]@{
        RndisAndAdbSeconds = $sharingSeconds
        HttpsViaUsb = $httpsViaUsb
        CellularUpstream = $cellularUpstream
        PhoneRadiosRestored = $restoredRadios
        UsbRestored = $restoredUsb
        UsbRestoreSeconds = $restoreSeconds
        ReverseTunnelRestored = $restoreVpn
        SecondsFromDesktopLaunch = $vpnSeconds
    } | ConvertTo-Json
}

if (-not $httpsViaUsb -or -not $restoredUsb -or -not $restoreVpn -or
    ($Cellular -and (-not $cellularUpstream -or -not $restoredRadios))) {
    throw 'The complete USB tethering round trip was not verified.'
}
