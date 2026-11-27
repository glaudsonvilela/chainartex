package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func executionHostname() string { name, _ := os.Hostname(); return name }

func (e *Engine) toolRunTerminal(ctx context.Context, workDir, command, cwd string, seconds int) string {
	if !e.cfg.AllowTerminal {
		return "Terminal indisponível: CHAINARTEX_ALLOW_TERMINAL não está habilitado neste servidor."
	}
	if strings.TrimSpace(command) == "" {
		return "Informe command para executar."
	}
	if len(command) > 32768 {
		return "Comando excede 32 KiB; salve um script e execute-o."
	}
	if seconds <= 0 {
		seconds = 300
	}
	seconds = min(seconds, 900)
	if cwd == "" {
		cwd = workDir
	} else if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(workDir, cwd)
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return "Diretório de execução inexistente: " + cwd
	}
	// Exclusive, unpredictable log files preserve long installation/browser output.
	logFile, err := os.CreateTemp(workDir, ".terminal-*.log")
	if err != nil {
		return "Erro ao criar log: " + err.Error()
	}
	defer logFile.Close()
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "/bin/bash", "-c", command)
	cmd.Dir = cwd
	// Tools do not need the model provider's credentials in their environment.
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"LANG=C.UTF-8",
		"DEBIAN_FRONTEND=noninteractive",
		"TERM=dumb",
		"PYTHONWARNINGS=ignore",
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	exitCode := 0
	if err != nil {
		exitCode = -1
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
	}
	info, statErr := logFile.Stat()
	if statErr != nil {
		return "Erro ao consultar log: " + statErr.Error()
	}
	const limit = 12000
	start := max(int64(0), info.Size()-limit)
	_, _ = logFile.Seek(start, io.SeekStart)
	output, _ := io.ReadAll(io.LimitReader(logFile, limit))
	result := map[string]any{"exit_code": exitCode, "timed_out": runCtx.Err() == context.DeadlineExceeded, "output": string(output), "output_truncated": start > 0, "log_file": filepath.Base(logFile.Name()), "cwd": cwd, "uid": os.Geteuid()}
	if err != nil {
		result["error"] = fmt.Sprint(err)
	}
	encoded, _ := json.Marshal(result)
	return string(encoded)
}
