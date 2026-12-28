# Tests the run-collector.cmd block of scripts/install.ps1 on a real
# Windows host (CI: windows-latest). Runs only the lines between
# "# BEGIN wrapper" and "# END wrapper" in a scratch folder, with a
# stand-in collector.exe, then runs the wrapper. The stand-in counts its
# runs in a file and exits 0 (a self-update), then 2 (a missing token, or
# a panic), then waits to be stopped. Nothing is downloaded or registered.
#
#   pwsh -File scripts/test-install-wrapper.ps1
$ErrorActionPreference = "Stop"
$src   = Get-Content -Raw (Join-Path $PSScriptRoot "install.ps1")
$begin = $src.IndexOf("# BEGIN wrapper")
$end   = $src.IndexOf("# END wrapper")
if ($begin -lt 0 -or $end -le $begin) { throw "wrapper markers not found in install.ps1" }
$block = $src.Substring($begin, $end - $begin)

$dir = Join-Path ([System.IO.Path]::GetTempPath()) ("wrapper-test-" + [guid]::NewGuid())
New-Item -ItemType Directory $dir | Out-Null
$failed = 0
function Check($ok, $what) {
  if ($ok) { Write-Host "ok   - $what" } else { Write-Host "FAIL - $what"; $script:failed++ }
}
# Runs the wrapper until the stand-in has been started $want times or
# $limit seconds have passed, then ends it. Returns the starts and seconds.
function Run-Wrapper($want, $limit) {
  $clock = [System.Diagnostics.Stopwatch]::StartNew()
  $cmd = Start-Process cmd.exe -ArgumentList "/c", "`"$dir\run-collector.cmd`"" -WindowStyle Hidden -PassThru
  do {
    Start-Sleep -Milliseconds 500
    $runs = @(Get-Content "$dir\runs.txt" -ErrorAction SilentlyContinue).Count
  } while ($runs -lt $want -and $clock.Elapsed.TotalSeconds -lt $limit)
  $seconds = [int]$clock.Elapsed.TotalSeconds
  & taskkill.exe /T /F /PID $cmd.Id | Out-Null
  Start-Sleep -Seconds 1
  return @($runs, $seconds)
}
try {
  $exe   = "$dir\collector.exe"
  $stand = "$dir\stand-in.exe"
  Set-Content -Encoding ascii "$dir\stand-in.cs" @'
using System;
using System.IO;
class StandIn {
  static int Main() {
    string runs = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "runs.txt");
    int before = File.Exists(runs) ? File.ReadAllLines(runs).Length : 0;
    File.AppendAllText(runs, "run\n");
    if (before >= 2) System.Threading.Thread.Sleep(600000);
    return before == 0 ? 0 : 2;
  }
}
'@
  & "$env:SystemRoot\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo "/out:$stand" "$dir\stand-in.cs"
  if ($LASTEXITCODE -ne 0) { throw "could not compile the stand-in collector" }
  & ([scriptblock]::Create($block))
  Check (Test-Path "$dir\run-collector.cmd") "the wrapper is written"

  # A power cut between the two renames: no collector.exe, only .prev.
  Copy-Item $stand "$exe.prev"
  $seen = Run-Wrapper 3 120
  Check ($seen[0] -ge 1) "the wrapper starts the collector"
  Check ($seen[0] -ge 2) "an update's exit 0 is started again"
  Check ($seen[0] -eq 3) "exit 2 is started again, so a release that panics can be rolled back"
  Check ($seen[1] -ge 60) "exit 2 waits a minute first ($($seen[1]) seconds in all)"
  Check (Test-Path $exe) "a missing collector.exe is restored from collector.exe.prev"
  Check (-not (Test-Path "$exe.prev")) "collector.exe.prev was moved, not copied"

  # An update on trial: both exist. The previous build must stay put.
  Copy-Item $stand "$exe.prev"
  Remove-Item "$dir\runs.txt"
  Run-Wrapper 1 30 | Out-Null
  Check (Test-Path "$exe.prev") "with collector.exe present, collector.exe.prev is left alone"
} finally {
  Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
}
if ($failed -ne 0) { throw "$failed wrapper check(s) failed" }
Write-Host "all wrapper checks passed"
