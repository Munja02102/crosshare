# Pravi gotovu verziju od grane main i ostavlja je u folderu "nova" pored
# programa. Program je tamo sam nadje i ponudi u prozoru Verzije.
# Pokrece se iz bilo kog foldera: powershell -File tools\release.ps1
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
Push-Location $root
try {
    if ((git rev-parse --abbrev-ref HEAD) -ne 'main') { throw 'Verzija se pravi samo od grane main (iz korena projekta).' }
    if (git status --porcelain) { throw 'Ima nesacuvanih izmena, prvo komituj.' }
    $folder = Join-Path $root 'nova'
    New-Item -ItemType Directory -Force $folder | Out-Null
    $note = Join-Path $folder 'verzija.json'
    if (Test-Path $note) { Remove-Item $note } # dok ga nema, program ne gleda ostatak
    go build -trimpath -ldflags '-s -w -H windowsgui' -o (Join-Path $folder 'crosshare.exe') .
    if ($LASTEXITCODE) { throw 'Izgradnja nije uspela.' }
    $p = Start-Process (Join-Path $folder 'crosshare.exe') "-describe `"$note.tmp`"" -Wait -PassThru
    if ($p.ExitCode) { throw 'Opis verzije nije napravljen.' }
    Move-Item "$note.tmp" $note
    $v = Get-Content $note -Raw -Encoding utf8 | ConvertFrom-Json
    "Verzija $($v.Version) je spremna u $folder"
}
finally { Pop-Location }
