# Installs or updates the DataDack CLI on Windows, for this user.
#
#   DATADACK_VERSION      version to install, such as 1.2.0 (default: the latest)
#   DATADACK_INSTALL_DIR  folder for the command
#                         (default: %LOCALAPPDATA%\Programs\datadack)
#
# While the repository is private it needs a GitHub login that can read it:
# GITHUB_TOKEN, GH_TOKEN, or the one of the gh command.

function Install-DataDackCli {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads slow
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repo = 'DataDack/cli'
    $api = 'https://api.github.com'

    $arch = $env:PROCESSOR_ARCHITEW6432
    if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    switch ($arch) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw "There is no build for $arch." }
    }

    $token = $env:GITHUB_TOKEN
    if (-not $token) { $token = $env:GH_TOKEN }
    if (-not $token -and (Get-Command gh -ErrorAction SilentlyContinue)) {
        try { $token = gh auth token 2>$null } catch { $token = $null }
    }
    $headers = @{ 'User-Agent' = 'datadack-installer' }
    if ($token) { $headers['Authorization'] = "Bearer $token" }

    $which = 'latest'
    if ($env:DATADACK_VERSION) { $which = 'tags/v' + $env:DATADACK_VERSION.TrimStart('v') }
    try {
        $release = Invoke-RestMethod -UseBasicParsing -Headers $headers -Uri "$api/repos/$repo/releases/$which"
    } catch {
        throw "No release was found. While $repo is private, sign in first with: gh auth login`n$($_.Exception.Message)"
    }
    $version = $release.tag_name.TrimStart('v')
    Write-Host "Installing DataDack CLI $version (windows/$arch)"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $file = "datadack_${version}_windows_${arch}.zip"
        foreach ($name in 'checksums.txt', $file) {
            $asset = $release.assets | Where-Object { $_.name -eq $name }
            if (-not $asset) { throw "Release $($release.tag_name) has no $name." }
            $h = $headers.Clone()
            $h['Accept'] = 'application/octet-stream'
            Invoke-WebRequest -UseBasicParsing -Headers $h -Uri $asset.url -OutFile (Join-Path $tmp $name)
        }
        $want = Get-Content (Join-Path $tmp 'checksums.txt') |
            ForEach-Object { $sum, $of = $_ -split '\s+', 2; if ($of -eq $file) { $sum } }
        $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp $file)).Hash
        if (-not $want -or $want -ne $got) { throw "$file does not match its checksum; nothing was installed." }

        $new = Join-Path $tmp 'new'
        Expand-Archive -Path (Join-Path $tmp $file) -DestinationPath $new

        $dir = $env:DATADACK_INSTALL_DIR
        if (-not $dir) { $dir = Join-Path $env:LOCALAPPDATA 'Programs\datadack' }
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $exe = Join-Path $dir 'datadack.exe'
        # Windows lets a running program be renamed, not overwritten.
        $old = "$exe.old"
        Remove-Item -Force $old -ErrorAction SilentlyContinue
        if (Test-Path $exe) { Move-Item -Force $exe $old }
        try {
            Copy-Item (Join-Path $new 'datadack.exe') $exe
        } catch {
            if (Test-Path $old) { Move-Item -Force $old $exe }
            throw
        }
        Remove-Item -Force $old -ErrorAction SilentlyContinue
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }

    $path = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (($path -split ';') -notcontains $dir) {
        [Environment]::SetEnvironmentVariable('Path', (@($path, $dir) | Where-Object { $_ }) -join ';', 'User')
    }
    if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$env:Path;$dir" }

    Write-Host "Installed $exe"
    Write-Host ''
    Write-Host 'To start, run:'
    Write-Host '  datadack login'
}

Install-DataDackCli
