# "Open terminal" on real Windows: open a window, tell the server it belongs to a Claude session,
# and check that focus finds it, restores it when minimized, and asks Windows to bring it forward.
$ErrorActionPreference = 'Stop'
$fail = 0
function Check($name, $got, $want) {
  if ($got -eq $want) { "PASS  $name" } else { "FAIL  ${name}: got '$got', want '$want'"; $script:fail = 1 }
}
Add-Type -Namespace CI -Name Win -MemberDefinition @'
[DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
[DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
[DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int n);
[DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
'@

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$bin = (Resolve-Path (Join-Path $PSScriptRoot "..\..\dist\drift-windows-$arch.exe")).Path
"binary: $bin"

# The process-tree walk, which only runs on Windows: it must reach this PowerShell.
$where = & $bin --where | ConvertFrom-Json
Check "--where reports Windows" $where.os 'windows'
Check "the process tree reaches this PowerShell ($PID)" ($where.pids -contains $PID) $true

$env:DRIFT_PORT = '7791'
$url = 'http://127.0.0.1:7791'
$server = Start-Process $bin -ArgumentList '--no-open' -PassThru -WindowStyle Hidden
Start-Sleep 1

# A window owned by a known process: a small form in a second PowerShell.
$form = 'Add-Type -AssemblyName System.Windows.Forms; $f = New-Object System.Windows.Forms.Form; $f.Text = "drift-ci"; [System.Windows.Forms.Application]::Run($f)'
$owner = Start-Process powershell -ArgumentList '-NoProfile', '-Command', $form -PassThru
$h = [IntPtr]::Zero
for ($i = 0; $i -lt 40 -and $h -eq [IntPtr]::Zero; $i++) { Start-Sleep -Milliseconds 250; $owner.Refresh(); $h = $owner.MainWindowHandle }
Check "the test window opened" ($h -ne [IntPtr]::Zero) $true

function Post($sid, $term) {
  $body = @{ hook_event_name = 'Stop'; session_id = $sid; cwd = 'C:\work\proj'; _drift_term = $term } | ConvertTo-Json -Depth 4
  Invoke-RestMethod -Method Post -Uri "$url/event" -Body $body -ContentType 'application/json' | Out-Null
}
function Focus($sid) { (Invoke-RestMethod -Method Post -Uri "$url/focus" -Body (@{ sid = $sid } | ConvertTo-Json) -ContentType 'application/json').result }

# The session's ancestors: a process with no window first, then the window's owner.
Post 'win' @{ os = 'windows'; pids = @($server.Id, $owner.Id) }
Post 'gone' @{ os = 'windows'; pids = @(999999) }
Start-Sleep -Milliseconds 500

Check "focus finds the session's window" (Focus 'win') 'ok'
[void][CI.Win]::ShowWindow($h, 6)                                   # minimize it
Start-Sleep -Milliseconds 300
Check "the window is minimized before the next test" ([CI.Win]::IsIconic($h)) $true
Check "focus on a minimized window" (Focus 'win') 'ok'
Start-Sleep -Milliseconds 300
Check "  and restores it" ([CI.Win]::IsIconic($h)) $false
# With no window among the session's processes, focus falls back to any Windows Terminal window.
$wt = @(Get-Process WindowsTerminal -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne [IntPtr]::Zero })
if ($wt.Count -gt 0) {
  Check "focus with no session window falls back to Windows Terminal" (Focus 'gone') 'ok'
} else {
  Check "focus with no window to find explains why" (Focus 'gone') 'no window found'
}

# Whether Windows really let it come to the front. A machine nobody is using may refuse, so this
# is reported, not judged.
$fg = [CI.Win]::GetForegroundWindow(); $fgPid = 0
[void][CI.Win]::GetWindowThreadProcessId($fg, [ref]$fgPid)
"INFO  window in front after focus: $(if ($fgPid -eq $owner.Id) { 'the test window (raised)' } else { "another window (process $fgPid)" })"

Stop-Process -Id $owner.Id, $server.Id -Force
exit $fail
