$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force -Path bin | Out-Null
foreach ($tool in 'prometheus','alertmanager') {
    $version = if ($tool -eq 'prometheus') { '3.5.0' } else { '0.28.1' }
    $name = "$tool-$version.windows-amd64.zip"
    $url = "https://github.com/prometheus/$tool/releases/download/v$version"
    $hash = (Invoke-RestMethod "$url/sha256sums.txt") -split "`n" | Where-Object { $_.Trim().EndsWith($name) }
    if (!$hash) { throw 'No checksum' }
    if (!(Test-Path "bin/$name")) { Invoke-WebRequest "$url/$name" -OutFile "bin/$name" }
    if ((Get-FileHash "bin/$name").Hash -ne ($hash -split ' ')[0]) { throw 'Invalid checksum' }
    if (!(Test-Path "bin/$tool-$version.windows-amd64")) {
        Expand-Archive -LiteralPath "bin/$name" -DestinationPath bin
    }
    Write-Output "$name verified"
}
