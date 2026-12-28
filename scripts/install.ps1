# One-command install for the Elixir MCP collector on Windows (PowerShell).
# Downloads the release .exe for this machine, verifies its SHA-256, and
# registers a Scheduled Task (built into Windows - no extra tooling) that
# starts it at logon, through a small loop that restarts it if it stops.
#
# The copy published with each release is PINNED (scripts/pin-installers.sh):
# it installs that release's .exe, checked against the checksums baked in
# below, so once you have verified this file against the release's signed
# SHA256SUMS (README, "3. Run it") nothing it downloads needs trusting.
# The copy in the repository resolves the Latest release instead.
#
#   powershell -ExecutionPolicy Bypass -File install.ps1
#
# Requires a .env in the current directory (see .env.example) with
# CR_API_TOKEN and ELIXIR_API_TOKEN. No Node, no AWS, no git needed.
$ErrorActionPreference = "Stop"
$repo = "jthingelstad/elixir-mcp-collector"
$dir  = (Get-Location).Path
if (-not (Test-Path "$dir\.env")) {
  Write-Error "No .env here. Copy .env.example to .env and fill in CR_API_TOKEN + ELIXIR_API_TOKEN first."
}

# .env holds two secrets: give it a user-only ACL (issue #6) - inheritance
# off, and exactly two entries, you (the account the Scheduled Task runs
# as) and SYSTEM (the OS itself). Then read it back and check. A failure
# here warns rather than stops the install; `collector doctor` does not
# inspect Windows ACLs, so this is the place it is set.
# (scripts/test-install-acl.ps1 runs the block between the markers.)
# BEGIN env-acl
$envPath = "$dir\.env"
$me      = [System.Security.Principal.WindowsIdentity]::GetCurrent().User
$system  = New-Object System.Security.Principal.SecurityIdentifier("S-1-5-18")
try {
  $acl = New-Object System.Security.AccessControl.FileSecurity
  $acl.SetAccessRuleProtection($true, $false)
  foreach ($sid in @($me, $system)) {
    $acl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule($sid, "FullControl", "Allow")))
  }
  Set-Acl -LiteralPath $envPath -AclObject $acl

  $check  = Get-Acl -LiteralPath $envPath
  $others = @($check.GetAccessRules($true, $true, [System.Security.Principal.SecurityIdentifier]) |
    Where-Object { $_.IdentityReference -ne $me -and $_.IdentityReference -ne $system })
  if (-not $check.AreAccessRulesProtected -or $others.Count -ne 0) {
    throw "the ACL read back still grants $($others.Count) other account(s)"
  }
  Write-Host "Restricted .env to your account (and SYSTEM)."
} catch {
  Write-Warning "Could not restrict .env to your account: $($_.Exception.Message)"
  Write-Warning "It holds two secrets. Fix it by hand: icacls `"$envPath`" /inheritance:r /grant:r `"$($env:USERNAME):F`""
}
# END env-acl

$arch = $env:PROCESSOR_ARCHITECTURE
switch ($arch) {
  "ARM64" { $asset = "collector_windows_arm64.exe" }
  default { $asset = "collector_windows_amd64.exe" }  # AMD64
}
$exe = "$dir\collector.exe"

# BEGIN verify
# Filled in by release.yml in the copy each release publishes; empty here.
# (scripts/test-install-verify.ps1 runs the block between the markers,
# as published and pinned.)
$PinnedTag = ''
$PinnedSums = ''
# Resolve the release ONCE so the binary and its checksums cannot come
# from two different builds if Latest moves between the requests.
# ($ErrorActionPreference is already Stop at the top of this script, so
# a failed request throws rather than warning and carrying on.)
if ($PinnedTag) {
  $tag = $PinnedTag
} else {
  $tag = (Invoke-RestMethod -Uri "https://api.github.com/repos/$repo/releases/latest").tag_name
}
if (-not $tag) { throw "Could not resolve the latest release of $repo." }
$base = "https://github.com/$repo/releases/download/$tag"

Write-Host "Downloading $asset ($tag)..."
# Download beside the target, never onto it: a failed or unverified
# install must leave a working collector exactly where it was.
$tmp  = "$dir\.collector.$PID.exe"
$sums = "$dir\.sums.$PID"
try {
  Invoke-WebRequest -Uri "$base/$asset" -OutFile $tmp
  if ($PinnedSums) {
    # The checksums came with this installer, from the same signed release.
    Set-Content -LiteralPath $sums -Value $PinnedSums -Encoding ascii
  } else {
    try {
      Invoke-WebRequest -Uri "$base/SHA256SUMS" -OutFile $sums
    } catch {
      throw "Could not download SHA256SUMS for $tag - refusing to install unverified."
    }
  }

  $sumLines = @(Select-String -Path $sums -Pattern "\s\*?$([regex]::Escape($asset))$")
  if ($sumLines.Count -ne 1) {
    throw "SHA256SUMS for $tag has $($sumLines.Count) entries for $asset (expected exactly 1) - refusing to install."
  }
  $want = $sumLines[0].Line.Split(" ")[0].ToLower()
  if ($want -notmatch '^[0-9a-f]{64}$') {
    throw "Malformed checksum for $asset in $tag - refusing to install."
  }
  $got = (Get-FileHash -Algorithm SHA256 $tmp).Hash.ToLower()
  if ($want -ne $got) {
    throw "SHA256 mismatch for $asset in $tag - refusing to install.`n  expected $want`n  got      $got"
  }
  Write-Host "SHA256 verified against $tag."

  # Verified: only now replace whatever is already installed. Windows
  # will not overwrite a running .exe, so a collector from an earlier
  # install is stopped first: its task (which ends the loop), then the
  # process itself. The task is registered and started again below.
  Stop-ScheduledTask -TaskName "ElixirMCPCollector" -ErrorAction SilentlyContinue
  $running = @(Get-Process | Where-Object { $_.Path -eq $exe })
  if ($running.Count -ne 0) {
    Write-Host "Stopping the collector that is running..."
    $running | Stop-Process -Force -ErrorAction SilentlyContinue
    $running | Wait-Process -Timeout 30 -ErrorAction SilentlyContinue
  }
  Move-Item -Force $tmp $exe
} finally {
  Remove-Item $tmp, $sums -ErrorAction SilentlyContinue
}
# END verify

$taskName = "ElixirMCPCollector"
$env:ELIXIR_MCP_ENV_FILE = "$dir\.env"
$trigger = New-ScheduledTaskTrigger -AtLogOn
# Restart on failure, keep running indefinitely.
$settings = New-ScheduledTaskSettingsSet -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -ExecutionTimeLimit ([TimeSpan]::Zero) -StartWhenAvailable
# The task runs a wrapper, which is what gives it the env-file location.
# Self-update and rollback swap the running .exe with two renames
# (Windows cannot replace a running .exe in one); if the machine loses
# power between them, collector.exe is missing and collector.exe.prev
# holds the previous build. The wrapper puts it back before starting.
# It is also the loop that keeps the collector running: a self-update
# exits 0 to be started again, which Task Scheduler takes for a finished
# task, so until 2026-12-27 an update stopped the collector until the
# next logon. Every exit is started again after 10 seconds, exit 2 after
# a minute. Exit 2 is a missing token, which a restart cannot fix, but on
# Windows a new release that panics exits 2 as well, and it must be
# started again to be rolled back, so the loop never stops on it as
# run-forever.sh does. (ping is the wait: timeout.exe refuses to run
# without a console.)
# (scripts/test-install-wrapper.ps1 runs the block between the markers.)
# BEGIN wrapper
$wrapper = "$dir\run-collector.cmd"
@(
  "@echo off"
  "set ELIXIR_MCP_ENV_FILE=$dir\.env"
  ":run"
  "if not exist `"$exe`" if exist `"$exe.prev`" move /y `"$exe.prev`" `"$exe`" >nul"
  "`"$exe`""
  "if %errorlevel%==2 (set wait=61) else (set wait=11)"
  "ping -n %wait% 127.0.0.1 >nul"
  "goto run"
) -join "`r`n" | Out-File -Encoding ascii $wrapper
# END wrapper
$action = New-ScheduledTaskAction -Execute "cmd.exe" -Argument "/c `"$wrapper`""

Unregister-ScheduledTask -TaskName $taskName -Confirm:$false -ErrorAction SilentlyContinue
Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Settings $settings -Description "Elixir MCP collector" | Out-Null
Start-ScheduledTask -TaskName $taskName
Write-Host "Installed + started as Scheduled Task '$taskName'. Logs go to stdout;"
Write-Host "to capture them, edit run-collector.cmd to append '>> collector.log 2>&1'."
