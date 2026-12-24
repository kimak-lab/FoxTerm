# Installs or updates FoxTerm from GitHub Releases, for the current user only.
#
#   irm https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.ps1 | iex
#
# Options, as environment variables:
#   VERSION      release to install, such as v1.2.3 (default: the latest)
#   INSTALL_DIR  where to put the program (default: %LOCALAPPDATA%\Programs\FoxTerm)
#
# This also has to work in Windows PowerShell 5.1.

# Everything is in a function, so that a partly downloaded script does nothing, and so that the
# settings below do not change the user's PowerShell.
function Install-FoxTerm {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads very slow
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repository = 'kimak-lab/FoxTerm'
    # The key in build/release.pub, for ssh-keygen. scripts/sign-release.sh checks that.
    $releaseKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJOQl04XJBzrnkpMWs7mfV3r4HmTl+NIgRU2JIiy4diE'

    if ([Environment]::OSVersion.Platform -ne 'Win32NT') { throw 'This script is for Windows. Use install.sh on Linux and macOS.' }
    if ([Environment]::OSVersion.Version.Build -lt 17763) { throw 'Windows 10 version 1809 or newer is required.' }
    $machine = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($machine) {
        'AMD64' { 'amd64' }
        'ARM64' { 'arm64' }
        default { throw "There is no release for $machine." }
    }
    $tar = Join-Path $env:SystemRoot 'System32\tar.exe'
    if (-not (Test-Path $tar)) { throw "$tar is required." }
    $sshKeygen = Join-Path $env:SystemRoot 'System32\OpenSSH\ssh-keygen.exe'
    if (-not (Test-Path $sshKeygen)) {
        $found = Get-Command ssh-keygen.exe -ErrorAction SilentlyContinue | Select-Object -First 1
        if (-not $found) { throw 'ssh-keygen is required to check the signature. Add the optional feature "OpenSSH Client" in the Windows settings. Nothing was installed.' }
        $sshKeygen = $found.Source
    }

    $tag = $env:VERSION
    if (-not $tag) { $tag = (Invoke-RestMethod -UseBasicParsing "https://api.github.com/repos/$repository/releases/latest").tag_name }
    $tag = 'v' + ($tag -replace '^v', '')
    if ($tag -notmatch '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$') { throw 'No release found.' }

    $folder = if ($env:INSTALL_DIR) { $env:INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\FoxTerm' }
    $folder = (New-Item -ItemType Directory -Force $folder).FullName
    $exe = Join-Path $folder 'foxterm.exe'
    $name = "foxterm-$tag-windows-$arch.tar.gz"
    $base = "https://github.com/$repository/releases/download/$tag"
    $temp = (New-Item -ItemType Directory (Join-Path ([IO.Path]::GetTempPath()) ('foxterm-' + [Guid]::NewGuid()))).FullName
    try {
        Write-Host "Downloading foxterm $tag for windows-$arch..."
        foreach ($file in 'SHA256SUMS', 'SHA256SUMS.sshsig', $name) {
            Invoke-WebRequest -UseBasicParsing "$base/$file" -OutFile (Join-Path $temp $file)
        }

        # PowerShell would change the line ends of what it passes on, so cmd.exe reads the file. The
        # names are relative, because the path of the folder can contain characters special to cmd.exe.
        [IO.File]::WriteAllText((Join-Path $temp 'signers'), "foxterm $releaseKey`n")
        $check = New-Object Diagnostics.ProcessStartInfo
        $check.FileName = $env:ComSpec
        $check.Arguments = '/d /c "ssh-keygen.exe -Y verify -f signers -I foxterm -n foxterm -s SHA256SUMS.sshsig < SHA256SUMS >nul 2>&1"'
        $check.WorkingDirectory = $temp
        $check.UseShellExecute = $false
        $check.EnvironmentVariables['PATH'] = Split-Path $sshKeygen
        $process = [Diagnostics.Process]::Start($check)
        $process.WaitForExit()
        if ($process.ExitCode -ne 0) { throw 'The signature is not valid. Nothing was installed.' }

        $digest = (Get-FileHash -Algorithm SHA256 (Join-Path $temp $name)).Hash.ToLowerInvariant()
        if ((Get-Content (Join-Path $temp 'SHA256SUMS')) -cnotcontains "$digest  $name") {
            throw "The checksum of $name does not match. Nothing was installed."
        }

        & $tar -xzf (Join-Path $temp $name) -C $temp foxterm.exe
        if ($LASTEXITCODE -ne 0) { throw 'Cannot unpack the archive. Nothing was installed.' }

        # A program that is running can be renamed, but not replaced. The app removes these later.
        $old = "$exe.old.$([DateTime]::UtcNow.Ticks)"
        if (Test-Path $exe) { Move-Item $exe $old }
        try { Move-Item (Join-Path $temp 'foxterm.exe') $exe }
        catch {
            if (Test-Path $old) { Move-Item $old $exe }
            throw
        }
        Remove-Item "$exe.old.*" -ErrorAction SilentlyContinue
    }
    finally { Remove-Item -Recurse -Force $temp -ErrorAction SilentlyContinue }
    Write-Host "Installed $exe"

    $shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path ([Environment]::GetFolderPath('Programs')) 'FoxTerm.lnk'))
    $shortcut.TargetPath = $exe
    $shortcut.WorkingDirectory = $env:USERPROFILE
    $shortcut.Description = 'Control your AI CLIs from one window'
    $shortcut.Save()

    # Read and written as it is stored, so that variables such as %USERPROFILE% in it are kept.
    $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
    $path = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    if (($path -split ';') -notcontains $folder) {
        $key.SetValue('Path', (@($path.TrimEnd(';'), $folder) -ne '' -join ';'), 'ExpandString')
        # Changing any variable in this way tells the other programs about the new PATH.
        [Environment]::SetEnvironmentVariable('FOXTERM_INSTALL', '1', 'User')
        [Environment]::SetEnvironmentVariable('FOXTERM_INSTALL', $null, 'User')
        Write-Host 'Added it to your PATH, for terminals that you open from now on.'
    }
    $key.Close()

    $client = 'Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
    $webView = "HKLM:\SOFTWARE\WOW6432Node\$client", "HKLM:\SOFTWARE\$client", "HKCU:\SOFTWARE\$client" |
        Where-Object { (Get-ItemProperty $_ -ErrorAction SilentlyContinue).pv }
    if (-not $webView) {
        Write-Warning 'The app needs the WebView2 runtime. Install it from https://developer.microsoft.com/microsoft-edge/webview2/'
    }

    Write-Host "`nOpen FoxTerm from the Start menu. To let Claude Code control the app, run:"
    Write-Host "  claude mcp add -s user foxterm -- `"$exe`" mcp"
}

Install-FoxTerm
