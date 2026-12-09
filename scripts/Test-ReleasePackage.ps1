param(
 [string]$Artifacts = (Join-Path (Split-Path $PSScriptRoot -Parent) 'build\release\artifacts'),
 [switch]$SkipSourceArchive
)
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.IO.Compression.FileSystem
$version=Get-Content -Raw (Join-Path (Split-Path $PSScriptRoot -Parent) 'version.json') | ConvertFrom-Json
$prefix='USB-Relay-'+$version.version
$portableName=$prefix+'-windows-x64-portable.zip'
$artifactsExpected=@($portableName,($prefix+'-windows-x64-setup.exe'),($prefix+'-android.apk'),'BUILD-INFO.json')
$artifactsExpected+=@(python (Join-Path $PSScriptRoot 'package-cli.py') --output $Artifacts --verify)
if ($LASTEXITCODE -ne 0) {throw 'Linux and macOS CLI archive verification failed'}
if (-not $SkipSourceArchive) {$artifactsExpected+=$prefix+'-source.zip'}
$entries=@(Get-ChildItem -LiteralPath $Artifacts -Force)
if (@($entries | Where-Object PSIsContainer).Count -or (Compare-Object ($artifactsExpected+@('SHA256SUMS.txt')) @($entries.Name) -CaseSensitive)) {
 throw 'Release directory does not match the expected artifacts for this version'
}
$archive=[IO.Compression.ZipFile]::OpenRead((Join-Path $Artifacts $portableName))
try {
 $names=@($archive.Entries | ForEach-Object {$_.FullName.Replace('\','/')})
 foreach($required in @('UsbRelay.exe','usb-relayd.exe','usb-transfer-lab.apk','coreclr.dll','LICENSE.txt','START-HERE.html','THIRD_PARTY_NOTICES.md','BUILD-INFO.json','docs/INSTALLATION-CLI.md')) {
  if ($required -notin $names) {throw "Missing release file: $required"}
 }
 foreach($name in $names) {
  if ($name -match '(^|/)(\.local|\.git|progress\.md|desktop-plan\.md)(/|$)' -or $name -match '\.(jks|keystore|dpapi|pfx|p12)$' -or $name -match '(^|/)(adb\.exe|AdbWinApi\.dll|AdbWinUsbApi\.dll)$') {throw "Forbidden release payload: $name"}
 }
 $noticeFiles=@($names | Where-Object {$_ -match 'third_party/.*(LICENSE|NOTICE)'})
 if ($noticeFiles.Count -lt 8) {throw 'Missing dependency/runtime license notices'}
} finally {$archive.Dispose()}
$checksummed=@(foreach($line in Get-Content -LiteralPath (Join-Path $Artifacts 'SHA256SUMS.txt')) {
 if ($line -cnotmatch '^([a-f0-9]{64})  ([A-Za-z0-9._-]+)$') {throw ('Invalid checksum line length: '+$line.Length+' content: '+$line)}
 $name=$Matches[2]
 if ($name -cnotin $artifactsExpected) {throw "Unexpected checksum entry: $name"}
 if ((Get-FileHash -LiteralPath (Join-Path $Artifacts $name) -Algorithm SHA256).Hash.ToLowerInvariant() -cne $Matches[1]) {throw "Release checksum mismatch: $name"}
 $name
})
if (Compare-Object $artifactsExpected $checksummed -CaseSensitive) {throw 'Checksum list does not match the expected artifacts'}
Write-Output 'PASS: self-contained release, required guides/licenses, no private state or Google SDK binaries, matching SHA-256 checksums'
