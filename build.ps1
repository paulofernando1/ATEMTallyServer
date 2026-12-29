# ==============================================================================
# Tally Server Pro v2.0 - Isolated Go + Wails Build Script
# ==============================================================================
# Runs tests and compiles the standalone Windows Executable (CGO_ENABLED=0)
# inside %TEMP% to prevent Google Drive synchronization file locks.
# Preserves dist/config.json if present.
# ==============================================================================

$ErrorActionPreference = "Stop"

$ProjectDir = $PSScriptRoot
$ExternalTempDir = Join-Path $env:TEMP "ATEMTallyServer_Build"
$DistDir = Join-Path $ProjectDir "dist"

Write-Host ">>> Preparing isolated build directory: $ExternalTempDir"
if (Test-Path $ExternalTempDir) {
    Remove-Item -Recurse -Force $ExternalTempDir -ErrorAction SilentlyContinue
}
New-Item -ItemType Directory -Path $ExternalTempDir -Force | Out-Null

# Copy Go sources, embedded frontend, and Windows resources to external temp directory
Copy-Item -Path (Join-Path $ProjectDir "go.mod") -Destination $ExternalTempDir
Copy-Item -Path (Join-Path $ProjectDir "go.sum") -Destination $ExternalTempDir
Copy-Item -Path (Join-Path $ProjectDir "*.go") -Destination $ExternalTempDir
Copy-Item -Path (Join-Path $ProjectDir "Tally.png") -Destination $ExternalTempDir
Copy-Item -Path (Join-Path $ProjectDir "internal") -Destination $ExternalTempDir -Recurse
Copy-Item -Path (Join-Path $ProjectDir "frontend") -Destination $ExternalTempDir -Recurse
Copy-Item -Path (Join-Path $ProjectDir "winres") -Destination $ExternalTempDir -Recurse

$prevPwd = Get-Location
try {
    Set-Location $ExternalTempDir
    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"

    # Ensure go-winres is available for icon, PerMonitorV2 manifest, and version resource embedding
    $goBinDir = Join-Path (go env GOPATH) "bin"
    $winresExe = Join-Path $goBinDir "go-winres.exe"
    if (!(Test-Path $winresExe)) {
        Write-Host ">>> Installing go-winres..."
        go install github.com/tc-hib/go-winres@latest
        if ($LASTEXITCODE -ne 0) {
            throw "Failed to install go-winres"
        }
    }

    Write-Host ">>> Preparing 256x256 icon & generating Windows .syso resources..."
    Add-Type -AssemblyName System.Drawing
    $srcImg = [System.Drawing.Image]::FromFile((Join-Path $ExternalTempDir "Tally.png"))
    $bmp = New-Object System.Drawing.Bitmap(256, 256, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::HighQuality
    $g.Clear([System.Drawing.Color]::Transparent)
    $scale = [Math]::Min(256.0 / $srcImg.Width, 256.0 / $srcImg.Height)
    $w = [int][Math]::Round($srcImg.Width * $scale)
    $h = [int][Math]::Round($srcImg.Height * $scale)
    $x = [int]((256 - $w) / 2)
    $y = [int]((256 - $h) / 2)
    $g.DrawImage($srcImg, $x, $y, $w, $h)
    $bmp.Save((Join-Path $ExternalTempDir "winres\icon_256.png"), [System.Drawing.Imaging.ImageFormat]::Png)
    $g.Dispose()
    $bmp.Dispose()
    $srcImg.Dispose()

    & $winresExe make --in "winres\winres.json" --arch amd64
    if ($LASTEXITCODE -ne 0) {
        throw "go-winres failed with exit code $LASTEXITCODE"
    }

    Write-Host ">>> Running Go unit & integration tests..."
    go test -v -count=1 ./...
    if ($LASTEXITCODE -ne 0) {
        throw "Go tests failed with exit code $LASTEXITCODE"
    }

    Write-Host ">>> Compiling TallyServerPro.exe (Wails v2 + WebView2, Pure Go)..."
    New-Item -ItemType Directory -Path (Join-Path $ExternalTempDir "dist") -Force | Out-Null
    $BuiltExe = Join-Path $ExternalTempDir "dist\TallyServerPro.exe"
    go build -tags "desktop,production" -trimpath -ldflags "-H windowsgui -s -w" -o $BuiltExe .
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed with exit code $LASTEXITCODE"
    }

    if (!(Test-Path $DistDir)) {
        New-Item -ItemType Directory -Path $DistDir -Force | Out-Null
    }
    $TargetExe = Join-Path $DistDir "TallyServerPro.exe"
    Copy-Item -Path $BuiltExe -Destination $TargetExe -Force

    $sizeMB = [math]::Round((Get-Item $TargetExe).Length / 1MB, 2)
    Write-Host ">>> SUCCESS: Executable generated at: $TargetExe ($sizeMB MB)" -ForegroundColor Green
}
finally {
    Set-Location $prevPwd
    if (Test-Path $ExternalTempDir) {
        Remove-Item -Recurse -Force $ExternalTempDir -ErrorAction SilentlyContinue
    }
}
