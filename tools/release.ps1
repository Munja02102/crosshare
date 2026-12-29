# Pravi gotovu verziju od grane main i ostavlja je u folderu "nova" pored
# programa. Program je tamo sam nadje i ponudi u prozoru Verzije.
# Sa -GitHub je posle toga i objavi, pa je svaki racunar sam povuce.
# Pokrece se iz bilo kog foldera: powershell -File tools\release.ps1 [-GitHub]
param([switch]$GitHub)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$place = 'https://github.com/Munja02102/crosshare-verzije.git' # isto kao onlineHome u online.go
Push-Location $root
try {
    if ((git rev-parse --abbrev-ref HEAD) -ne 'main') { throw 'Verzija se pravi samo od grane main (iz korena projekta).' }
    if (git status --porcelain) { throw 'Ima nesacuvanih izmena, prvo komituj.' }
    $folder = Join-Path $root 'nova'
    New-Item -ItemType Directory -Force $folder | Out-Null
    $exe = Join-Path $folder 'crosshare.exe'
    $note = Join-Path $folder 'verzija.json'
    if (Test-Path $note) { Remove-Item $note } # dok ga nema, program ne gleda ostatak
    go build -trimpath -ldflags '-s -w -H windowsgui' -o $exe .
    if ($LASTEXITCODE) { throw 'Izgradnja nije uspela.' }
    $p = Start-Process $exe "-describe `"$note.tmp`"" -Wait -PassThru
    if ($p.ExitCode) { throw 'Opis verzije nije napravljen.' }
    Move-Item "$note.tmp" $note
    $v = Get-Content $note -Raw -Encoding utf8 | ConvertFrom-Json
    "Verzija $($v.Version) je spremna u $folder"
    if (-not $GitHub) { return }

    # Na GitHub ide samo gotov program i njegov opis, potpisan kljucem iz
    # config.json. Sam kljuc ne ide nigde. Tamo stoji uvek samo jedna verzija.
    $out = Join-Path ([IO.Path]::GetTempPath()) "crosshare-izdanje-$PID"
    New-Item -ItemType Directory $out | Out-Null
    try {
        $p = Start-Process $exe "-sign `"$out\izdanje.json`" -config `"$root\config.json`"" -Wait -PassThru
        if ($p.ExitCode) { throw 'Verzija nije potpisana. Da li je config.json u korenu projekta?' }
        Copy-Item $exe (Join-Path $out "crosshare-$($v.Build).exe")
        [IO.File]::WriteAllText("$out\README.md", "# CrosShare $($v.Version)`n`nOdavde program sam preuzima novu verziju. Kod nije ovde.`n")
        $name, $mail = (git config user.name), (git config user.email)
        if ($mail -notlike '*@users.noreply.github.com') { throw 'Autor komita mora da bude skrivena GitHub adresa.' }
        git -C $out init --quiet --initial-branch=main
        git -C $out config core.autocrlf false
        git -C $out add --all
        git -C $out -c "user.name=$name" -c "user.email=$mail" commit --quiet -m "CrosShare $($v.Version)"
        if ($LASTEXITCODE) { throw 'Komit nije uspeo.' }
        git -C $out push --quiet --force $place main
        if ($LASTEXITCODE) { throw "Slanje nije uspelo. Da li postoji javni repozitorijum $place i da li si prijavljen?" }
        "Verzija $($v.Version) je na GitHub-u. Racunari je vide u roku od pola sata, ili odmah na dugme Proveri ima li nove."
    }
    finally { Remove-Item -Recurse -Force $out }
}
finally { Pop-Location }