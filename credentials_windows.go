//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func powershell(ctx context.Context, script string) *exec.Cmd {
	p := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, p, "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}
func promptCredentials(ctx context.Context) (savedCredentials, error) {
	var c savedCredentials
	// Static code only. Credentials travel through an anonymous pipe, never arguments or files.
	const script = `Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$f=New-Object Windows.Forms.Form
$f.Text='Drive lah MCP - First-time setup'
$f.Size=New-Object Drawing.Size(480,330)
$f.StartPosition='CenterScreen'
$f.TopMost=$true
$f.FormBorderStyle='FixedDialog'
$f.MaximizeBox=$false
$l=New-Object Windows.Forms.Label
$l.Text='Enter your Drive lah email and password. They are sent only to Drive lah authentication and saved encrypted for this Windows account. Never paste credentials into your AI chat.'
$l.Location=New-Object Drawing.Point(20,15)
$l.Size=New-Object Drawing.Size(430,65)
$f.Controls.Add($l)
$u=New-Object Windows.Forms.TextBox
$u.Location=New-Object Drawing.Point(20,110)
$u.Size=New-Object Drawing.Size(420,24)
$p=New-Object Windows.Forms.TextBox
$p.Location=New-Object Drawing.Point(20,170)
$p.Size=New-Object Drawing.Size(420,24)
$p.UseSystemPasswordChar=$true
foreach($item in @(@('Email',85),@('Password',145))){$label=New-Object Windows.Forms.Label;$label.Text=$item[0];$label.Location=New-Object Drawing.Point(20,$item[1]);$f.Controls.Add($label)}
$f.Controls.Add($u);$f.Controls.Add($p)
$ok=New-Object Windows.Forms.Button
$ok.Text='Sign in and save';$ok.Location=New-Object Drawing.Point(20,220);$ok.Width=160
$ok.Add_Click({if($u.Text.Trim() -and $p.Text){$f.DialogResult='OK';$f.Close()}})
$f.Controls.Add($ok);$f.AcceptButton=$ok
$cancel=New-Object Windows.Forms.Button
$cancel.Text='Cancel';$cancel.Location=New-Object Drawing.Point(200,220);$cancel.DialogResult='Cancel';$f.Controls.Add($cancel);$f.CancelButton=$cancel
if($f.ShowDialog() -eq 'OK'){[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false);[Console]::Write((@{username=$u.Text.Trim();password=$p.Text}|ConvertTo-Json -Compress))}else{exit 2}
$p.Clear();$f.Dispose()`
	cmd := powershell(ctx, script)
	var output bytes.Buffer
	cmd.Stdout = &output
	if cmd.Run() != nil {
		return c, errors.New("setup cancelled or unavailable; run the app directly on your Windows desktop, or use --env-file")
	}
	b := output.Bytes()
	defer clear(b)
	if len(b) > 65536 || json.Unmarshal(b, &c) != nil {
		return c, errors.New("setup window returned invalid input")
	}
	return c, nil
}
func setupNotice(message string) {
	// JSON quoting is not shell quoting: use stdin for message data, never interpolation.
	cmd := powershell(context.Background(), `Add-Type -AssemblyName System.Windows.Forms; $m=[Console]::In.ReadToEnd(); [void][Windows.Forms.MessageBox]::Show($m,'Drive lah MCP')`)
	cmd.Stdin = bytes.NewBufferString(message)
	_ = cmd.Run()
}
