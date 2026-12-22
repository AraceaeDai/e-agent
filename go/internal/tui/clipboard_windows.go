package tui

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// Check for bitmap data before intercepting Ctrl+V. Convert in memory using
// Windows PowerShell, with no user-provided arguments or temporary files.
func init() {
	user := windows.NewLazySystemDLL("user32.dll")
	available := user.NewProc("IsClipboardFormatAvailable")
	sequence := user.NewProc("GetClipboardSequenceNumber")
	clipboardReader = func() func(context.Context) ([]byte, error) {
		const cfBitmap = 2
		if ok, _, _ := available.Call(cfBitmap); ok == 0 {
			return nil
		}
		before, _, _ := sequence.Call()
		return func(ctx context.Context) ([]byte, error) {
			dir, err := windows.GetSystemDirectory()
			if err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-STA", "-Command", readBitmap)
			cmd.Dir = dir
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			data, err := cmd.Output()
			after, _, _ := sequence.Call()
			if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 2 {
				return nil, errors.New("剪贴板图片超过 4 MiB")
			}
			if err != nil || before != after {
				return nil, errors.New("读取剪贴板图片失败或内容已改变，请重新粘贴")
			}
			return data, nil
		}
	}
}

const readBitmap = `
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms
$image = [Windows.Forms.Clipboard]::GetImage()
$buffer = New-Object IO.MemoryStream
$image.Save($buffer, [Drawing.Imaging.ImageFormat]::Png)
if ($buffer.Length -gt 4MB) { exit 2 }
$buffer.WriteTo([Console]::OpenStandardOutput())
`
