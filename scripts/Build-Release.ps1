param(
 [string]$Sdk = "$env:LOCALAPPDATA\Android\Sdk",
 [string]$Jdk = "$env:ProgramFiles\Android\Android Studio\jbr",
 [string]$InnoCompiler = '',
 [switch]$SkipSourceArchive
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
Add-Type -AssemblyName System.Security
. "$PSScriptRoot\WindowsPayload.ps1"
$root = Split-Path $PSScriptRoot -Parent
Push-Location $root
$oldKey=$env:USB_RELAY_KEYSTORE
$oldPassword=$env:USB_RELAY_SIGNING_PASSWORD
$stage=$null
$stagedInventory=$null
$backup=$null
$promoted=$false
try {
 $version=Get-Content -Raw version.json | ConvertFrom-Json
 $build=Join-Path $root 'build'
 $release=Join-Path $build 'release'
 $output=Join-Path $release 'windows-x64'
 $artifacts=Join-Path $release 'artifacts'
 $inventory=Join-Path $release 'windows-x64.sha256'
 foreach ($directory in @($build,$release,$output,$artifacts)) {
  if ((Test-Path -LiteralPath $directory) -and ((Get-Item -LiteralPath $directory -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
   throw 'Release directories must not be reparse points'
  }
 }
 if (Test-Path -LiteralPath $inventory) {$null=Read-WindowsPayloadInventory $inventory}
 if (@(Get-Process -Name UsbRelay -ErrorAction SilentlyContinue | Where-Object {$_.Path -eq (Join-Path $output 'UsbRelay.exe')}).Count -gt 0) { throw 'Exit the release app before rebuilding it' }
 $expectedBuildRoot=[IO.Path]::GetFullPath((Join-Path $root 'build\release'))+[IO.Path]::DirectorySeparatorChar
 $resolvedOutput=[IO.Path]::GetFullPath($output)
 if (-not $resolvedOutput.StartsWith($expectedBuildRoot,[StringComparison]::OrdinalIgnoreCase)) {throw 'Release output escapes generated build directory'}
 if (Test-Path -LiteralPath $output) {
  Remove-Item -LiteralPath $output -Recurse -Force
 }
 New-Item -ItemType Directory -Force -Path $output | Out-Null
 if (-not $env:USB_RELAY_KEYSTORE) {
  $signing=Join-Path $env:LOCALAPPDATA 'UsbRelayMaintainer\signing'
  $env:USB_RELAY_KEYSTORE=Join-Path $signing 'usb-relay-release.jks'
  $bytes=[IO.File]::ReadAllBytes((Join-Path $signing 'password.dpapi'))
  $env:USB_RELAY_SIGNING_PASSWORD=[Text.Encoding]::UTF8.GetString([Security.Cryptography.ProtectedData]::Unprotect($bytes,$null,[Security.Cryptography.DataProtectionScope]::CurrentUser))
 }
 try {
  & "$root\build-android.ps1" -PublicRelease -Sdk $Sdk -Jdk $Jdk
 } finally {
  # Only the Android build signs. Later tools must not inherit the key path or password.
  $env:USB_RELAY_KEYSTORE=$null
  $env:USB_RELAY_SIGNING_PASSWORD=$null
 }
 if ($LASTEXITCODE -ne 0) { throw 'Public Android build failed' }
 $apk=Join-Path $root 'build\public\usb-transfer-lab.apk'
 $certText=Get-Content -Raw packaging\android-signing-certificate.pem
 $certBytes=[Convert]::FromBase64String(($certText -replace '-----BEGIN CERTIFICATE-----|-----END CERTIFICATE-----|\s',''))
 $sha=[Security.Cryptography.SHA256]::Create()
 $expected=([BitConverter]::ToString($sha.ComputeHash($certBytes))).Replace('-','').ToLowerInvariant()
 $sha.Dispose()
 $certOutput=& "$Sdk\build-tools\37.0.0\apksigner.bat" verify --print-certs $apk
 if ($LASTEXITCODE -ne 0 -or -not ($certOutput -match [regex]::Escape($expected))) { throw 'APK signer does not match the committed public release certificate' }
 go build -trimpath -o build/usb-relayd.exe ./cmd/usb-relayd
 if ($LASTEXITCODE -ne 0) { throw 'Release relay build failed' }
 $manifest=@{
  'usb-relayd.exe'=(Get-FileHash build\usb-relayd.exe -Algorithm SHA256).Hash.ToLowerInvariant()
  'usb-transfer-lab.apk'=(Get-FileHash $apk -Algorithm SHA256).Hash.ToLowerInvariant()
  'companionPackage'=$version.androidPackage
  'stateDirectory'='UsbRelay'
 }
 $manifest | ConvertTo-Json | Set-Content build\assets.manifest.json -Encoding UTF8
 dotnet publish desktop/UsbRelay/UsbRelay.csproj -c Release -r win-x64 --self-contained true -p:RuntimeFrameworkVersion=$($version.dotnetRuntime) -p:Version=$($version.version) -p:DebugType=None -p:DebugSymbols=false -o $output --nologo
 if ($LASTEXITCODE -ne 0) { throw 'Self-contained desktop publish failed' }
 Copy-Item build\usb-relayd.exe $output -Force
 Copy-Item $apk (Join-Path $output 'usb-transfer-lab.apk') -Force
 Copy-Item build\assets.manifest.json $output -Force
 foreach($file in @('README.md','THIRD_PARTY_NOTICES.md','SECURITY.md','PRIVACY.md')) { Copy-Item -LiteralPath $file -Destination $output -Force }
 Copy-Item LICENSE (Join-Path $output 'LICENSE.txt') -Force
 Copy-Item docs\START-HERE.html (Join-Path $output 'START-HERE.html') -Force
 $notices=Join-Path $output 'third_party'
 New-Item -ItemType Directory -Path $notices | Out-Null
 $checkoutNotices=Get-Item -LiteralPath (Join-Path $root 'third_party') -Force
 if (-not $checkoutNotices.PSIsContainer -or ($checkoutNotices.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
  throw 'Checkout notice directory must be a regular directory'
 }
 foreach($name in @('btree-LICENSE','gvisor-LICENSE','inno-setup-LICENSE.txt','x-exp-LICENSE','x-sys-LICENSE','x-time-LICENSE')) {
  $source=Get-Item -LiteralPath (Join-Path $checkoutNotices.FullName $name) -Force
  if ($source.PSIsContainer -or ($source.Attributes -band [IO.FileAttributes]::ReparsePoint)) {throw "Invalid checkout notice: $name"}
  Copy-Item -LiteralPath $source.FullName -Destination $notices
 }
 foreach($relative in Get-Content -LiteralPath packaging\public-docs.txt -Encoding UTF8) {
  if (-not $relative.StartsWith('docs/',[StringComparison]::Ordinal) -or -not (Test-WindowsPayloadPath $relative)) {throw 'Unsafe public documentation path'}
  $destination=Join-Path $output $relative
  New-Item -ItemType Directory -Force -Path (Split-Path $destination -Parent) | Out-Null
  Copy-Item -LiteralPath (Join-Path $root $relative) -Destination $destination -Force
 }
 go list -m all | Set-Content (Join-Path $output 'modules.txt') -Encoding UTF8
 $goRoot=go env GOROOT
 Copy-Item -LiteralPath (Join-Path $goRoot 'LICENSE') -Destination (Join-Path $notices 'go-LICENSE.txt')
 $nugetRoot=if($env:NUGET_PACKAGES){$env:NUGET_PACKAGES}else{Join-Path $env:USERPROFILE '.nuget\packages'}
 $runtimeNotices=@{
  'microsoft.netcore.app.runtime.win-x64'=@('LICENSE.TXT','THIRD-PARTY-NOTICES.TXT')
  'microsoft.windowsdesktop.app.runtime.win-x64'=@('LICENSE')
 }
 foreach($package in $runtimeNotices.Keys) {
  $packageRoot=Join-Path $nugetRoot ($package+'\'+$version.dotnetRuntime)
  foreach($name in $runtimeNotices[$package]) {
   Copy-Item -LiteralPath (Join-Path $packageRoot $name) -Destination (Join-Path $notices ($package+'-'+$name))
  }
 }
 $buildInfo=@{version=$version.version;androidPackage=$version.androidPackage;androidSigningCertificateSHA256=$expected;go=(go version);dotnetSDK=(dotnet --version);dotnetRuntime=$version.dotnetRuntime;source=$version.repository}
 $previousPreference=$ErrorActionPreference
 $ErrorActionPreference='Continue'
 $commit=git rev-parse --verify HEAD 2>$null
 $commitExit=$LASTEXITCODE
 $ErrorActionPreference=$previousPreference
 if ($commitExit -eq 0) {$buildInfo.commit=$commit.Trim()}
 $buildInfo | ConvertTo-Json | Set-Content (Join-Path $output 'BUILD-INFO.json') -Encoding UTF8
 $payloadInventory=@(Get-WindowsPayloadInventory $output | Sort-Object)
 $selfTest=Start-Process -FilePath (Join-Path $output 'UsbRelay.exe') -ArgumentList @('--self-test','--output',('"'+(Join-Path $root '.local\release-preview.png')+'"')) -WindowStyle Hidden -Wait -PassThru
 if ($selfTest.ExitCode -ne 0) {throw 'Release desktop self-test failed'}
 $prefix='USB-Relay-'+$version.version
 $stage=Join-Path $release ('artifacts-stage-'+[guid]::NewGuid())
 New-Item -ItemType Directory -Path $stage | Out-Null
 $stagedInventory=$stage+'.sha256'
 [IO.File]::WriteAllLines($stagedInventory,[string[]]$payloadInventory)
 $portableName=$prefix+'-windows-x64-portable.zip'
 $apkName=$prefix+'-android.apk'
 $names=@($portableName,$apkName,'BUILD-INFO.json',($prefix+'-windows-x64-setup.exe'))
 Compress-Archive -Path (Join-Path $output '*') -DestinationPath (Join-Path $stage $portableName)
 Copy-Item $apk (Join-Path $stage $apkName)
 Copy-Item (Join-Path $output 'BUILD-INFO.json') $stage
 if (-not $InnoCompiler) {$InnoCompiler=Join-Path $root '.local\release-tools\InnoSetup7\ISCC.exe'}
 if (-not (Test-Path -LiteralPath $InnoCompiler)) {throw 'Inno Setup compiler not found. Run the approved scripts/Install-InnoSetup.ps1 first'}
 & $InnoCompiler '/Q' ('/DVersion='+$version.version) ('/DSourceDir='+$output) ('/DOutputDir='+$stage) packaging\usb-relay.iss
 if ($LASTEXITCODE -ne 0) {throw 'Installer build failed'}
 $names+=@(python scripts/package-cli.py --output $stage)
 if ($LASTEXITCODE -ne 0) {throw 'Linux and macOS CLI package build failed'}
 if (-not $SkipSourceArchive) {
  python scripts/package-source.py --version $version.version --output $stage
  if ($LASTEXITCODE -ne 0) {throw 'Corresponding source archive failed'}
  $names+=$prefix+'-source.zip'
 }
 $sums=@($names | Sort-Object | ForEach-Object { (Get-FileHash -LiteralPath (Join-Path $stage $_) -Algorithm SHA256).Hash.ToLowerInvariant()+'  '+$_ })
 # sha256sum on Linux reads a carriage return as part of the file name.
 [IO.File]::WriteAllText((Join-Path $stage 'SHA256SUMS.txt'),(($sums -join "`n")+"`n"),(New-Object Text.UTF8Encoding($false)))
 & "$PSScriptRoot\Test-ReleasePackage.ps1" -Artifacts $stage -PayloadInventory $stagedInventory -SkipSourceArchive:$SkipSourceArchive
 if (Test-Path -LiteralPath $artifacts) {
  $backup=Join-Path $release ('artifacts-previous-'+[guid]::NewGuid())
  [IO.Directory]::Move($artifacts,$backup)
 }
 try {
  [IO.Directory]::Move($stage,$artifacts)
  try {
   if ([IO.File]::Exists($inventory)) {
    [IO.File]::Replace($stagedInventory,$inventory,[NullString]::Value)
   } else {
    [IO.File]::Move($stagedInventory,$inventory)
   }
  } catch {
   [IO.Directory]::Move($artifacts,$stage)
   throw
  }
  $promoted=$true
 } catch {
  if ($backup) {[IO.Directory]::Move($backup,$artifacts)}
  throw
 }
 Get-ChildItem -LiteralPath $artifacts -File | Select-Object Name,Length
} finally {
 $env:USB_RELAY_KEYSTORE=$oldKey
 $env:USB_RELAY_SIGNING_PASSWORD=$oldPassword
 Pop-Location
 if ($stage -and (Test-Path -LiteralPath $stage)) {Remove-Item -LiteralPath $stage -Recurse -Force}
 if ($stagedInventory -and (Test-Path -LiteralPath $stagedInventory)) {Remove-Item -LiteralPath $stagedInventory -Force}
 if ($promoted -and $backup) {Remove-Item -LiteralPath $backup -Recurse -Force}
}
