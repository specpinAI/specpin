# Installs the latest specpin.exe into %LOCALAPPDATA%\Programs\specpin and adds that folder to your PATH.
$ErrorActionPreference = 'Stop'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$base = 'https://github.com/specpinAI/specpin-releases/releases/latest/download'
$file = "specpin_windows_$arch.zip"
$tmp = Join-Path $env:TEMP ("specpin-" + [guid]::NewGuid())
New-Item -ItemType Directory $tmp | Out-Null
try {
    Invoke-WebRequest "$base/$file" -OutFile "$tmp\$file" -UseBasicParsing
    Invoke-WebRequest "$base/checksums.txt" -OutFile "$tmp\checksums.txt" -UseBasicParsing
    $line = Select-String -Path "$tmp\checksums.txt" -Pattern " $([regex]::Escape($file))$"
    $got = (Get-FileHash "$tmp\$file" -Algorithm SHA256).Hash.ToLower()
    if (-not $line -or $line.Line.Split(' ')[0] -ne $got) {
        throw "The download of $file doesn't match its checksum. Nothing was installed."
    }
    $dir = Join-Path $env:LOCALAPPDATA 'Programs\specpin'
    New-Item -ItemType Directory -Force $dir | Out-Null
    Expand-Archive "$tmp\$file" -DestinationPath $dir -Force
}
finally {
    Remove-Item -Recurse -Force $tmp
}
$path = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($path -split ';') -notcontains $dir) {
    [Environment]::SetEnvironmentVariable('Path', "$path;$dir", 'User')
}
Write-Host "Installed $(& "$dir\specpin.exe" version) in $dir. Open a new terminal to use it."
