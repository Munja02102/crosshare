# Slika Podesavanja ili Verzije sa izmisljenim podacima, bez ijednog prozora na
# ekranu. Edge radi u pozadini, a animacije idu u pravom vremenu. Pravi program
# se ne dira, a mis se ne pomera.
#
#   powershell -ExecutionPolicy Bypass -File tools\slikaj.ps1 -Koraci koraci.json
#
# koraci.json je spisak koraka. Svaki moze da ima:
#   js    kod koji se izvrsi u stranici, na primer choose('prelaz')
#   wait  koliko milisekundi da saceka posle toga
#   file  ime slike u folderu -Folder
#   cpu   natpis: izmeri 5 s koliko procesora trosi prozor
#   print true ispise rezultat js koda (greske se ispisuju uvek)
#
# Rezimi su isti kao u TestSettingsPreview: 1, calm, alone, versions.
param(
    [Parameter(Mandatory)][string]$Koraci,
    [string]$Rezim = '1',
    [int]$Sirina = 1184,
    [int]$Visina = 841,
    [switch]$Tamno,
    [string]$Folder = (Join-Path ([IO.Path]::GetTempPath()) 'crosshare-slike'),
    [int]$Port = 9400
)
$ErrorActionPreference = 'Stop'
$steps = [IO.File]::ReadAllText((Resolve-Path $Koraci)) | ConvertFrom-Json
New-Item -ItemType Directory -Force $Folder | Out-Null
$Folder = (Resolve-Path $Folder).Path
$program = Join-Path (Split-Path $PSScriptRoot -Parent) 'program'
$test, $said = "$Folder\pregled.exe", "$Folder\pregled-$Port.txt"
go -C $program test -c -o $test .
if ($LASTEXITCODE) { throw 'Izgradnja nije uspela.' }

$server = $edge = $ws = $null
try {
    $env:CROSSHARE_UI_PREVIEW = $Rezim
    $server = Start-Process $test '-test.count=1', '-test.timeout=5m', '-test.v', '-test.run=TestSettingsPreview' -WorkingDirectory $program -RedirectStandardOutput $said -WindowStyle Hidden -PassThru
    $env:CROSSHARE_UI_PREVIEW = $null
    for ($i = 0; $i -lt 100 -and -not $url; $i++) {
        Start-Sleep -Milliseconds 100
        $m = Select-String $said -Pattern 'PREVIEW (\S+)' -ErrorAction SilentlyContinue
        if ($m) { $url = $m.Matches[0].Groups[1].Value }
    }
    if (-not $url) { throw 'Pregled se nije pokrenuo.' }

    $edge = Start-Process "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe" -PassThru -ArgumentList '--headless=new', '--hide-scrollbars', "--user-data-dir=`"$Folder\edge$Port`"", "--window-size=$Sirina,$Visina", "--remote-debugging-port=$Port", '--no-first-run', 'about:blank'
    for ($i = 0; $i -lt 60 -and -not $page; $i++) {
        try { $page = @(Invoke-RestMethod "http://127.0.0.1:$Port/json" -TimeoutSec 1 | ForEach-Object { $_ } | Where-Object type -eq 'page')[0] } catch { Start-Sleep -Milliseconds 200 }
    }
    if (-not $page) { throw 'Edge ne odgovara.' }
    $none = [Threading.CancellationToken]::None
    $ws = New-Object Net.WebSockets.ClientWebSocket
    $ws.ConnectAsync([Uri]$page.webSocketDebuggerUrl, $none).Wait()
    $script:id = 0
    $buf = New-Object byte[] 1048576

    function Send-Order($method, $params) {
        $script:id++
        $b = [Text.Encoding]::UTF8.GetBytes((@{ id = $script:id; method = $method; params = $params } | ConvertTo-Json -Depth 8 -Compress))
        $ws.SendAsync((New-Object ArraySegment[byte] (, $b)), 'Text', $true, $none).Wait()
        while ($true) {
            $in = New-Object IO.MemoryStream
            do { $r = $ws.ReceiveAsync((New-Object ArraySegment[byte] (, $buf)), $none).Result; $in.Write($buf, 0, $r.Count) } while (-not $r.EndOfMessage)
            $s = [Text.Encoding]::UTF8.GetString($in.ToArray())
            if ($s.StartsWith('{"id":' + $script:id + ',')) { return $s }
        }
    }
    function Get-Cpu {
        $each = @{} # po procesu, jer se neki ugase usput
        Get-CimInstance Win32_Process -Filter "Name='msedge.exe'" | Where-Object { $_.CommandLine -match "edge$Port\b" } | ForEach-Object { $each[$_.ProcessId] = ($_.KernelModeTime + $_.UserModeTime) / 10000 }
        $each
    }

    $theme = 'light'
    if ($Tamno) { $theme = 'dark' }
    $null = Send-Order 'Emulation.setDeviceMetricsOverride' @{ width = $Sirina; height = $Visina; deviceScaleFactor = 1; mobile = $false }
    $null = Send-Order 'Emulation.setEmulatedMedia' @{ features = @(@{ name = 'prefers-color-scheme'; value = $theme }) }
    $null = Send-Order 'Emulation.setFocusEmulationEnabled' @{ enabled = $true }
    $null = Send-Order 'Page.navigate' @{ url = $url }
    foreach ($s in $steps) {
        if ($s.js) {
            $r = Send-Order 'Runtime.evaluate' @{ expression = $s.js; awaitPromise = $true; returnByValue = $true; replMode = $true }
            if ($s.print -or $r -match 'exceptionDetails') { $r.Substring(0, [Math]::Min(900, $r.Length)) }
        }
        if ($s.wait) { Start-Sleep -Milliseconds $s.wait }
        if ($s.cpu) {
            $a = Get-Cpu; $t = Get-Date; Start-Sleep 5; $b = Get-Cpu; $used = 0
            foreach ($p in $b.Keys) { if ($a.ContainsKey($p)) { $used += $b[$p] - $a[$p] } }
            '{0}: {1:N1}% procesora' -f $s.cpu, ($used / ((Get-Date) - $t).TotalMilliseconds / [Environment]::ProcessorCount * 100)
        }
        if ($s.file) {
            $r = Send-Order 'Page.captureScreenshot' @{ format = 'png' }
            $k = $r.IndexOf('"data":"') + 8
            $to = Join-Path $Folder $s.file
            [IO.File]::WriteAllBytes($to, [Convert]::FromBase64String($r.Substring($k, $r.IndexOf('"', $k) - $k)))
            $to
        }
    }
}
finally {
    $env:CROSSHARE_UI_PREVIEW = $null
    if ($ws) { $ws.Dispose() }
    if ($edge) { $ErrorActionPreference = 'Continue'; $null = & taskkill /PID $edge.Id /T /F 2>$null }
    if ($server -and -not $server.HasExited) { Stop-Process -Id $server.Id }
    $global:LASTEXITCODE = 0
}
