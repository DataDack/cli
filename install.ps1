# Installs or updates the DataDack CLI on Windows, for this user.
#
#   DATADACK_VERSION      version to install, such as 1.2.0 (default: the latest)
#   DATADACK_INSTALL_DIR  folder for the command
#                         (default: %LOCALAPPDATA%\Programs\datadack)
#
# Windows blocks script files by default. Get-FileHash and Expand-Archive are
# script files in Windows PowerShell, so .NET does their work here.

function Install-DataDackCli {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads slow
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $releases = 'https://github.com/DataDack/cli/releases'

    $arch = $env:PROCESSOR_ARCHITEW6432
    if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    switch ($arch) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw "There is no build for $arch." }
    }

    $from = 'latest/download'
    if ($env:DATADACK_VERSION) { $from = 'download/v' + $env:DATADACK_VERSION.TrimStart('v') }

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $sums = Join-Path $tmp 'checksums.txt'
        try {
            Invoke-WebRequest -UseBasicParsing -Uri "$releases/$from/checksums.txt" -OutFile $sums
        } catch {
            throw "The release was not found at $releases`n$($_.Exception.Message)"
        }
        # The list of files also says which version is the latest.
        # Releases before 0.3.0 only have the old name, datadack.
        foreach ($name in 'ddc', 'datadack') {
            $line = Get-Content $sums | Where-Object { $_ -match "\s${name}_(.+)_windows_$arch\.zip$" } | Select-Object -First 1
            if ($line) { break }
        }
        if (-not $line) { throw "This release has no build for windows/$arch." }
        $want, $file = $line -split '\s+', 2
        $version = $file -replace "^${name}_" -replace "_windows_$arch\.zip$"
        Write-Host "Installing DataDack CLI $version (windows/$arch)"
        Invoke-WebRequest -UseBasicParsing -Uri "$releases/download/v$version/$file" -OutFile (Join-Path $tmp $file)
        $sha256 = [Security.Cryptography.SHA256]::Create()
        $zip = [IO.File]::OpenRead((Join-Path $tmp $file))
        try {
            $got = [BitConverter]::ToString($sha256.ComputeHash($zip)) -replace '-'
        } finally {
            $zip.Dispose()
            $sha256.Dispose()
        }
        if ($want -ne $got) { throw "$file does not match its checksum; nothing was installed." }

        $new = Join-Path $tmp 'new'
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        [IO.Compression.ZipFile]::ExtractToDirectory((Join-Path $tmp $file), $new)

        $dir = $env:DATADACK_INSTALL_DIR
        if (-not $dir) { $dir = Join-Path $env:LOCALAPPDATA 'Programs\datadack' }
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $exe = Join-Path $dir "$name.exe"
        $targets = @($exe)
        # Someone who had the old name keeps it.
        $before = Join-Path $dir 'datadack.exe'
        $renamed = $name -ne 'datadack' -and (Test-Path $before)
        if ($renamed) { $targets += $before }
        foreach ($target in $targets) {
            # Windows lets a running program be renamed, not overwritten.
            $old = "$target.old"
            Remove-Item -Force $old -ErrorAction SilentlyContinue
            if (Test-Path $target) { Move-Item -Force $target $old }
            try {
                Copy-Item (Join-Path $new "$name.exe") $target
            } catch {
                if (Test-Path $old) { Move-Item -Force $old $target }
                throw
            }
            Remove-Item -Force $old -ErrorAction SilentlyContinue
        }
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }

    $path = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (($path -split ';') -notcontains $dir) {
        [Environment]::SetEnvironmentVariable('Path', (@($path, $dir) | Where-Object { $_ }) -join ';', 'User')
    }
    if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$env:Path;$dir" }

    Write-Host "Installed $exe"
    if ($renamed) { Write-Host 'The command is now called ddc. The old name, datadack, still works.' }
    if ($env:DATADACK_VERSION) {
        # A chosen version stays. Versions before 0.2.0 do not know the command.
        try { & $exe update --auto notify 2>&1 | Out-Null } catch { }
    }
    Write-Host ''
    Write-Host 'To start, run:'
    Write-Host "  $name login"
}

Install-DataDackCli
