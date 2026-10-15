$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
$oldOS = $env:GOOS
$oldArch = $env:GOARCH
$oldCGO = $env:CGO_ENABLED
try {
    New-Item -ItemType Directory -Force dist | Out-Null
    $env:CGO_ENABLED = '0'
    foreach ($target in @('windows/amd64','windows/arm64','darwin/amd64','darwin/arm64','linux/amd64','linux/arm64')) {
        $parts = $target.Split('/')
        $env:GOOS = $parts[0]
        $env:GOARCH = $parts[1]
        $suffix = if ($parts[0] -eq 'windows') { '.exe' } else { '' }
        $name = "drivelah-host-$($parts[0])-$($parts[1])$suffix"
        go build -trimpath -ldflags='-s -w' -o "dist/$name" .
        if ($LASTEXITCODE -ne 0) { throw "Build failed: $target" }
        Write-Output "Built $name"
    }
    Get-ChildItem dist -File | Where-Object { $_.Name -ne 'SHA256SUMS.txt' } | Sort-Object Name | ForEach-Object {
        $sum = (Get-FileHash -Algorithm SHA256 -LiteralPath $_.FullName).Hash.ToLowerInvariant()
        "$sum  $($_.Name)"
    } | Set-Content dist/SHA256SUMS.txt -Encoding utf8
} finally {
    $env:GOOS = $oldOS
    $env:GOARCH = $oldArch
    $env:CGO_ENABLED = $oldCGO
    Pop-Location
}
