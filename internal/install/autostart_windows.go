package install

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func (m *Manager) verifyStartupTarget(boot bool) error { return m.verifyInstalledCommand() }

// Use the scheduler under the current account. Neither mode stores a password
// or runs as SYSTEM. Pass user-derived paths as data, never PowerShell source.
func platformAutostart(ctx context.Context, binary, action string, boot bool) (bool, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return false, err
	}
	mode := "login"
	if boot {
		mode = "boot"
	}
	ps := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-Command", schedulerScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Env = append(os.Environ(), "CT_STARTUP_MODE="+mode, "CT_STARTUP_ACTION="+action, "CT_STARTUP_BINARY="+binary)
	data, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, fmt.Errorf("Windows Task Scheduler %s %s failed (boot changes require elevation): %w: %s", mode, action, err, strings.TrimSpace(string(data)))
	}
	switch strings.TrimSpace(string(data)) {
	case "enabled":
		return true, nil
	case "disabled":
		return false, nil
	default:
		return false, errors.New("unexpected Task Scheduler response")
	}
}

// TASK_CREATE refuses name collisions. A task with different ownership,
// principal, action or trigger must be reviewed outside ChannelTerm.
const schedulerScript = `
$ErrorActionPreference = 'Stop'
$service = New-Object -ComObject Schedule.Service
$service.Connect()
$folder = $service.GetFolder('\')
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$name = "ChannelTerm-Host-$sid-$env:CT_STARTUP_MODE"
$boot = $env:CT_STARTUP_MODE -eq 'boot'
$triggerType = if ($boot) { 8 } else { 9 }
$logon = if ($boot) { 2 } else { 3 }
$marker = 'ChannelTerm managed HTTP Host v1'
$arguments = 'mcp autostart run'
$existing = $null
try { $existing = $folder.GetTask($name) } catch {
  if ($_.Exception.GetBaseException().HResult -ne -2147024894) { throw }
}
if ($null -ne $existing) {
  $d = $existing.Definition
  $principal = $d.Principal.UserId
  if ($principal -ne $sid) {
    $principal = ([Security.Principal.NTAccount]::new($principal)).Translate([Security.Principal.SecurityIdentifier]).Value
  }
  if ($d.RegistrationInfo.Description -ne $marker -or $principal -ne $sid -or
      $d.Actions.Count -ne 1 -or $d.Actions.Item(1).Type -ne 0 -or
      $d.Actions.Item(1).Path -ne $env:CT_STARTUP_BINARY -or
      $d.Actions.Item(1).Arguments -ne $arguments -or $d.Principal.LogonType -ne $logon -or
      $d.Triggers.Count -ne 1 -or $d.Triggers.Item(1).Type -ne $triggerType) {
    throw 'Refusing to change an unmanaged scheduled task.'
  }
  if ($env:CT_STARTUP_ACTION -eq 'disable') {
    $folder.DeleteTask($name,0)
    'disabled'
  } else {
    if ($env:CT_STARTUP_ACTION -eq 'enable') { $existing.Enabled = $true }
    if ($existing.Enabled -and $d.Triggers.Item(1).Enabled) { 'enabled' } else { 'disabled' }
  }
} elseif ($env:CT_STARTUP_ACTION -eq 'enable') {
  $d = $service.NewTask(0)
  $d.RegistrationInfo.Description = $marker
  $d.Principal.UserId = $sid
  $d.Principal.LogonType = $logon
  $d.Principal.RunLevel = 0
  $d.Settings.ExecutionTimeLimit = 'PT0S'
  $d.Settings.DisallowStartIfOnBatteries = $false
  $d.Settings.StopIfGoingOnBatteries = $false
  $trigger = $d.Triggers.Create($triggerType)
  if (!$boot) { $trigger.UserId = $sid }
  $exec = $d.Actions.Create(0)
  $exec.Path = $env:CT_STARTUP_BINARY
  $exec.Arguments = $arguments
  $null = $folder.RegisterTaskDefinition($name,$d,2,$sid,$null,$logon)
  'enabled'
} else { 'disabled' }
`
