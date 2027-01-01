# Installs the latest Actilo on Windows 10 and 11, for the current user only:
#   irm https://actilo.github.io/install.ps1 | iex
#
# It downloads the installer from the GitHub release, compares its SHA-256 with
# the one GitHub publishes, and runs it. No administrator rights are needed.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    if ([Environment]::OSVersion.Version.Major -lt 10) { throw 'Actilo needs Windows 10 or 11.' }
    $cpu = $env:PROCESSOR_ARCHITECTURE
    if ($env:PROCESSOR_ARCHITEW6432) { $cpu = $env:PROCESSOR_ARCHITEW6432 }
    switch ($cpu) {
        'AMD64' { $arch = 'x64' }
        'ARM64' { $arch = 'arm64' }
        default { throw "There is no Actilo installer for this processor ($cpu)." }
    }

    $release = Invoke-RestMethod -UseBasicParsing 'https://api.github.com/repos/HosniBelfeki/actilo/releases/latest' -Headers @{ 'User-Agent' = 'Actilo-install' }
    $file = $release.assets | Where-Object { $_.name -like "Actilo-Setup-*-$arch.exe" } | Select-Object -First 1
    if (-not $file) { throw "The latest release has no installer for $arch." }
    if ($file.digest -notmatch '^sha256:[0-9a-f]{64}$') { throw 'GitHub gave no checksum for the installer, so it was not downloaded.' }

    $dir = Join-Path ([IO.Path]::GetTempPath()) ('actilo-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $dir | Out-Null
    try {
        $setup = Join-Path $dir $file.name
        Write-Host ("Downloading {0} ({1:N1} MB)" -f $file.name, ($file.size / 1MB))
        Invoke-WebRequest -UseBasicParsing $file.browser_download_url -OutFile $setup
        $hash = (Get-FileHash -Algorithm SHA256 $setup).Hash
        if ("sha256:$hash" -ne $file.digest) { throw 'The download does not match its checksum, so it was not installed.' }

        Write-Host 'Installing'
        $run = Start-Process -FilePath $setup -ArgumentList '/SILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/CURRENTUSER' -Wait -PassThru
        if ($run.ExitCode -ne 0) { throw "The installer stopped with code $($run.ExitCode)." }
    }
    finally {
        Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
    }

    Write-Host ''
    Write-Host "Actilo $($release.tag_name) is installed. Open it from the Start menu and paste your model key."
    Write-Host 'In a new terminal: actilo connect claude-code'
}
