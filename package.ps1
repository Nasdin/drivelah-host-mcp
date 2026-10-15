$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    $output = Join-Path $PSScriptRoot 'release'
    New-Item -ItemType Directory -Force $output | Out-Null
    foreach ($arch in @('amd64','arm64')) {
        $stage = Join-Path $output ("windows-" + $arch)
        New-Item -ItemType Directory -Force $stage | Out-Null
        Copy-Item -LiteralPath "dist/drivelah-host-windows-$arch.exe" -Destination "$stage/drivelah-host.exe" -Force
        foreach ($file in @('Install.cmd','README.md','LICENSE','VERIFICATION.md','.env.example')) {
            Copy-Item -LiteralPath $file -Destination $stage -Force
        }
        Copy-Item -LiteralPath 'docs' -Destination $stage -Recurse -Force
        Copy-Item -LiteralPath 'third_party_licenses' -Destination $stage -Recurse -Force
        Compress-Archive -Path "$stage/*" -DestinationPath "$output/drivelah-host-windows-$arch.zip" -Force
    }
    $bundle = Join-Path $output 'bundle'
    New-Item -ItemType Directory -Force $bundle | Out-Null
    Copy-Item -LiteralPath 'dist/drivelah-host-windows-amd64.exe' -Destination "$bundle/drivelah-host.exe" -Force
    foreach ($file in @('manifest.json','README.md','LICENSE')) { Copy-Item -LiteralPath $file -Destination $bundle -Force }
    Copy-Item -LiteralPath 'third_party_licenses' -Destination $bundle -Recurse -Force
    Compress-Archive -Path "$bundle/*" -DestinationPath "$output/bundle.zip" -Force
    Move-Item -LiteralPath "$output/bundle.zip" -Destination "$output/drivelah-host-windows-amd64.mcpb" -Force
    foreach ($target in @('darwin-amd64','darwin-arm64','linux-amd64','linux-arm64')) {
        Copy-Item -LiteralPath "dist/drivelah-host-$target" -Destination $output -Force
    }
    Get-ChildItem -LiteralPath $output -File | Where-Object Name -ne 'SHA256SUMS.txt' | Sort-Object Name | ForEach-Object {
        (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant() + '  ' + $_.Name
    } | Set-Content -LiteralPath "$output/SHA256SUMS.txt" -Encoding ascii
} finally { Pop-Location }

