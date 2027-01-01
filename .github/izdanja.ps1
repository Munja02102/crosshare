# Pravi izdanje za svaku oznaku (v1.0, v2.1...) koja ga jos nema. Pokrece ga
# GitHub (workflows/izdanja.yml). Sa -Proba samo ispise sta bi uradio.
#
# Najnovija verzija mora da bude ona koju je napravio i potpisao
# tools/release.ps1, jer je programi sami preuzimaju. Ona stize u posebnoj grani
# refs/izdanja/<oznaka>. Starije se prave ovde, od koda sa te oznake.
param([switch]$Proba)
$ErrorActionPreference = 'Stop'
$list = Get-Content program/changelog.json -Raw -Encoding utf8 | ConvertFrom-Json
$kinds = [ordered]@{ novo = 'Novo'; bolje = 'Bolje'; popravljeno = 'Popravljeno' }
$tmp = Join-Path ([IO.Path]::GetTempPath()) "izdanja-$PID"
New-Item -ItemType Directory $tmp | Out-Null
for ($i = $list.Count - 1; $i -ge 0; $i--) {
    $v = $list[$i]
    $tag = "v$($v.version)"
    if (-not (git tag --list $tag)) { "$tag nema oznaku"; continue }
    if (-not $Proba) {
        gh release view $tag *> $null
        if ($LASTEXITCODE -eq 0) { "$tag vec postoji"; continue }
    }
    $dir = Join-Path $tmp $tag
    $signed = [bool](git ls-remote origin "refs/izdanja/$tag")
    if ($signed) {
        git fetch --quiet origin "refs/izdanja/$tag"
        git worktree add --quiet --detach $dir FETCH_HEAD
        $files = @("$dir/crosshare.exe", "$dir/izdanje.json")
    }
    elseif ($i -eq 0) { "$tag jos nije potpisana, preskacem je"; continue }
    else {
        git worktree add --quiet --detach $dir $tag
        $env:GOOS, $env:GOARCH = 'windows', 'amd64'
        # Do verzije 2.1 kod je stajao u korenu, a ne u folderu program.
        Push-Location $(if (Test-Path "$dir/program/go.mod") { "$dir/program" } else { $dir })
        go build -trimpath -ldflags '-s -w -H windowsgui' -o "$dir/crosshare.exe" .
        $bad = $LASTEXITCODE
        Pop-Location
        if ($bad) { throw "$tag ne moze da se izgradi" }
        $files = @("$dir/crosshare.exe")
    }
    foreach ($f in $files) { if (-not (Test-Path $f)) { throw "$tag nema $f" } }

    $text = @()
    foreach ($k in $kinds.Keys) {
        $lines = @($v.items | Where-Object kind -eq $k | ForEach-Object { "- $($_.text)" })
        if ($lines) { $text += "### $($kinds[$k])", '', $lines, '' }
    }
    $how = if ([version]$v.version -lt [version]'3.2') { 'pokreni ga kao administrator.' } else { 'pokreni ga. Administrator nije potreban.' }
    $text += '---', '', "Preuzmi ``crosshare.exe`` i $how"
    $note = Join-Path $tmp "$tag.md"
    [IO.File]::WriteAllText($note, (($text | ForEach-Object { $_ }) -join "`n"))
    "$tag : $($v.title), $($files.Count) fajla, najnovija: $($i -eq 0)"
    if ($Proba) { [IO.File]::ReadAllText($note); continue }
    gh release create $tag $files --verify-tag --title "$($v.version) - $($v.title)" --notes-file $note "--latest=$(($i -eq 0).ToString().ToLower())"
    if ($LASTEXITCODE) { throw "izdanje $tag nije napravljeno" }
}
git worktree list --porcelain | Select-String '^worktree (.*izdanja-.*)$' | ForEach-Object { git worktree remove --force $_.Matches[0].Groups[1].Value }
Remove-Item -Recurse -Force $tmp