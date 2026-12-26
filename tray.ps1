param(
  [Parameter(Mandatory = $true)][string]$Exe,
  [int]$WebPort = 3430,
  [int]$GatewayPort = 3425,
  [switch]$OpenOnStart
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

$script:Exe = $Exe
$script:Dir = Split-Path -Parent $Exe
$script:WebPort = $WebPort
$script:GatewayPort = $GatewayPort
$script:Url = "http://127.0.0.1:$WebPort/?k=$($env:MAGPIE_WEB_KEY)"
$logDir = Join-Path $env:TEMP 'magpie-tray'
if (-not (Test-Path $logDir)) { New-Item -ItemType Directory -Path $logDir -Force | Out-Null }
$script:OutLog = Join-Path $logDir 'magpie.out.log'
$script:ErrLog = Join-Path $logDir 'magpie.err.log'
$script:Proc = $null
$script:Tray = $null
$script:Form = $null
$script:ItemToggle = $null
$script:Timer = $null
$script:OpenTimer = $null
$script:OpenAttempts = 0

function Test-Port([int]$Port) {
  $client = New-Object System.Net.Sockets.TcpClient
  try {
    $ar = $client.BeginConnect('127.0.0.1', $Port, $null, $null)
    if (-not $ar.AsyncWaitHandle.WaitOne(150, $false)) { return $false }
    $client.EndConnect($ar)
    return $true
  } catch {
    return $false
  } finally {
    $client.Close()
  }
}

function Test-MagpieRunning {
  $p = $script:Proc
  if ($null -eq $p) { return $false }
  try {
    $p.Refresh()
    return -not $p.HasExited
  } catch {
    return $false
  }
}

function Update-Tray {
  if ($null -eq $script:Tray) { return }
  if (Test-MagpieRunning) {
    $script:Tray.Text = 'magpie - 运行中'
    $script:ItemToggle.Text = '停止服务'
  } else {
    $script:Tray.Text = 'magpie - 已停止'
    $script:ItemToggle.Text = '启动服务'
  }
}

function Start-Magpie {
  if (Test-MagpieRunning) { return }
  for ($i = 0; $i -lt 60 -and (Test-Port $script:GatewayPort); $i++) { Start-Sleep -Milliseconds 200 }
  try {
    $script:Proc = Start-Process -FilePath $script:Exe -ArgumentList @('serve', '--web') `
      -WorkingDirectory $script:Dir -WindowStyle Hidden -PassThru `
      -RedirectStandardOutput $script:OutLog -RedirectStandardError $script:ErrLog
  } catch {
    $script:Proc = $null
  }
  Update-Tray
}

function Stop-Magpie {
  $p = $script:Proc
  if ($null -ne $p) {
    try {
      if (-not $p.HasExited) { & taskkill.exe /PID $p.Id /T /F 2>$null | Out-Null }
    } catch {}
    try { [void]$p.WaitForExit(10000) } catch {}
  }
  for ($i = 0; $i -lt 60 -and (Test-Port $script:GatewayPort); $i++) { Start-Sleep -Milliseconds 200 }
  $script:Proc = $null
  Update-Tray
}

function Restart-Magpie {
  Stop-Magpie
  Start-Magpie
}

function Open-Page {
  Start-Process $script:Url
}

function Open-Log {
  if (Test-Path $script:OutLog) { Start-Process notepad.exe -ArgumentList @($script:OutLog) }
}

$createdNew = $false
$mutex = New-Object System.Threading.Mutex($true, 'Local\magpie-start-tray', [ref]$createdNew)
if (-not $createdNew) {
  [System.Windows.Forms.MessageBox]::Show('magpie 托盘已在运行，请在通知区域操作。', 'magpie') | Out-Null
  exit 0
}

$menu = New-Object System.Windows.Forms.ContextMenuStrip
$itemOpen = New-Object System.Windows.Forms.ToolStripMenuItem -ArgumentList '打开页面'
$itemOpen.add_Click({ Open-Page })
$itemRestart = New-Object System.Windows.Forms.ToolStripMenuItem -ArgumentList '重启服务'
$itemRestart.add_Click({ Restart-Magpie })
$itemToggle = New-Object System.Windows.Forms.ToolStripMenuItem -ArgumentList '停止服务'
$itemToggle.add_Click({ if (Test-MagpieRunning) { Stop-Magpie } else { Start-Magpie } })
$itemLog = New-Object System.Windows.Forms.ToolStripMenuItem -ArgumentList '查看日志'
$itemLog.add_Click({ Open-Log })
$itemExit = New-Object System.Windows.Forms.ToolStripMenuItem -ArgumentList '退出'
$itemExit.add_Click({
  Stop-Magpie
  $script:Tray.Visible = $false
  $script:Form.Close()
})
$script:ItemToggle = $itemToggle
[void]$menu.Items.Add($itemOpen)
[void]$menu.Items.Add($itemRestart)
[void]$menu.Items.Add($itemToggle)
[void]$menu.Items.Add($itemLog)
[void]$menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator))
[void]$menu.Items.Add($itemExit)

$tray = New-Object System.Windows.Forms.NotifyIcon
$script:Tray = $tray
$icon = $null
$iconPath = Join-Path $script:Dir 'internal\gui\icon-windows.ico'
if (Test-Path $iconPath) {
  try { $icon = New-Object System.Drawing.Icon -ArgumentList $iconPath } catch {}
}
if ($null -eq $icon) { try { $icon = [System.Drawing.Icon]::ExtractAssociatedIcon($script:Exe) } catch {} }
if ($null -eq $icon) { $icon = [System.Drawing.SystemIcons]::Application }
$tray.Icon = $icon
$tray.ContextMenuStrip = $menu
$tray.add_MouseClick({
  param($sender, $e)
  if ($e.Button -eq [System.Windows.Forms.MouseButtons]::Left -and $e.Clicks -eq 1) { Open-Page }
})
$tray.Visible = $true

$form = New-Object System.Windows.Forms.Form
$script:Form = $form
$form.ShowInTaskbar = $false
$form.FormBorderStyle = [System.Windows.Forms.FormBorderStyle]::None
$form.StartPosition = [System.Windows.Forms.FormStartPosition]::Manual
$form.Location = New-Object System.Drawing.Point(-32000, -32000)
$form.Size = New-Object System.Drawing.Size(1, 1)
$form.Show()

$timer = New-Object System.Windows.Forms.Timer
$script:Timer = $timer
$timer.Interval = 1000
$timer.add_Tick({ Update-Tray })
$timer.Start()

$openTimer = New-Object System.Windows.Forms.Timer
$script:OpenTimer = $openTimer
$openTimer.Interval = 500
$openTimer.add_Tick({
  $script:OpenAttempts++
  if (Test-Port $script:WebPort) {
    $script:OpenTimer.Stop()
    Open-Page
  } elseif ($script:OpenAttempts -ge 120) {
    $script:OpenTimer.Stop()
  }
})

try {
  Start-Magpie
  if ($OpenOnStart) { $openTimer.Start() }
  [System.Windows.Forms.Application]::Run($form)
} finally {
  if ($null -ne $script:Timer) { $script:Timer.Stop(); $script:Timer.Dispose() }
  if ($null -ne $script:OpenTimer) { $script:OpenTimer.Stop(); $script:OpenTimer.Dispose() }
  Stop-Magpie
  if ($null -ne $script:Tray) { $script:Tray.Visible = $false; $script:Tray.Dispose() }
  $menu.Dispose()
  if ($createdNew) { try { $mutex.ReleaseMutex() } catch {} }
  $mutex.Dispose()
}
