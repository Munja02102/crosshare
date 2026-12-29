# Pravi gotovu verziju od grane main i ostavlja je u folderu "nova" pored
# programa. Program je tamo sam nadje i ponudi u prozoru Verzije.
# Sa -GitHub je posle toga i objavi, pa je svaki racunar sam povuce.
# Pokrece se iz bilo kog foldera: powershell -File tools\release.ps1 [-GitHub]
param([switch]$GitHub)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
Push-Location $root
try {
    if ((git rev-parse --abbrev-ref HEAD) -ne 'main') { throw 'Verzija se pravi samo od grane main (iz korena projekta).' }
    if (git status --porcelain) { throw 'Ima nesacuvanih izmena, prvo komituj.' }
    $folder = Join-Path $root 'nova'
    New-Item -ItemType Directory -Force $folder | Out-Null
    $exe = Join-Path $folder 'crosshare.exe'
    $note = Join-Path $folder 'verzija.json'
    if (Test-Path $note) { Remove-Item $note } # dok ga nema, program ne gleda ostatak
    go -C program build -trimpath -ldflags '-s -w -H windowsgui' -o $exe .
    if ($LASTEXITCODE) { throw 'Izgradnja nije uspela.' }
    $p = Start-Process $exe "-describe `"$note.tmp`"" -Wait -PassThru
    if ($p.ExitCode) { throw 'Opis verzije nije napravljen.' }
    Move-Item "$note.tmp" $note
    $v = Get-Content $note -Raw -Encoding utf8 | ConvertFrom-Json
    "Verzija $($v.Version) je spremna u $folder"
    if (-not $GitHub) { return }

    # GitHub od oznake napravi izdanje na strani Releases (.github/izdanja.ps1).
    # Program i njegov opis, potpisan kljucem iz config.json, putuju u posebnoj
    # grani refs/izdanja/<oznaka>, koja se ne vidi medju granama. Kljuc ne ide nigde.
    $tag = "v$($v.Version)"
    if (git ls-remote origin "refs/tags/$tag") { throw "Verzija $($v.Version) je vec objavljena. Nova mora da ima novi broj u program\changelog.json." }
    $sign = Join-Path $folder 'izdanje.json'
    $p = Start-Process $exe "-sign `"$sign`" -config `"$root\config.json`"" -Wait -PassThru
    if ($p.ExitCode) { throw 'Verzija nije potpisana. Da li je config.json u korenu projekta?' }
    if ((git config user.email) -notlike '*@users.noreply.github.com') { throw 'Autor komita mora da bude skrivena GitHub adresa.' }
    $a = git hash-object -w --no-filters $exe
    $b = git hash-object -w --no-filters $sign
    $env:GIT_INDEX_FILE = Join-Path $folder 'spisak.tmp' # poseban spisak, da se pravi ne dira
    try {
        git update-index --add --cacheinfo "100644,$a,crosshare.exe" --cacheinfo "100644,$b,izdanje.json"
        $tree = git write-tree
    }
    finally { Remove-Item $env:GIT_INDEX_FILE -ErrorAction SilentlyContinue; $env:GIT_INDEX_FILE = $null }
    $commit = git commit-tree $tree -m "CrosShare $($v.Version)"
    if ($LASTEXITCODE -or -not $commit) { throw 'Izdanje nije spremljeno za slanje.' }
    git tag $tag
    git push --quiet origin "+${commit}:refs/izdanja/$tag"
    if (-not $LASTEXITCODE) { git push --quiet origin refs/heads/main refs/heads/dev "refs/tags/$tag" }
    if ($LASTEXITCODE) { git tag --delete $tag | Out-Null; throw 'Slanje nije uspelo. Da li si prijavljen na GitHub?' }
    "Verzija $($v.Version) je poslata. GitHub pravi izdanje, to traje minut ili dva."
}
finally { Pop-Location }