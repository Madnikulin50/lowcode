// Package executor — запуск штатных утилит вендоров на executor-хосте
// (рядом с системой РК; FR-1.2). Интерфейс позволяет тестировать
// коннекторы подменой Runner.
package executor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Runner выполняет команду на удалённом хосте и возвращает объединённый вывод.
type Runner interface {
	Run(ctx context.Context, host string, args ...string) (string, error)
}

// SSH — Runner поверх системного ssh (ключ из env BV_EXECUTOR_SSH_KEY).
type SSH struct {
	KeyFile string
	Timeout time.Duration
	User    string
}

func NewSSHFromEnv() *SSH {
	return &SSH{
		KeyFile: firstNonEmpty(os.Getenv("BV_EXECUTOR_SSH_KEY"), os.Getenv("BACKUP_SFTP_KEY")),
		User:    os.Getenv("BV_EXECUTOR_SSH_USER"),
		Timeout: 60 * time.Second,
	}
}

func (s *SSH) Run(ctx context.Context, host string, args ...string) (string, error) {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	remote := host
	if s.User != "" && !strings.Contains(host, "@") {
		remote = s.User + "@" + host
	}
	sshArgs := []string{
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "ConnectTimeout=10",
	}
	if s.KeyFile != "" {
		sshArgs = append(sshArgs, "-i", s.KeyFile)
	}
	sshArgs = append(sshArgs, remote)
	sshArgs = append(sshArgs, args...)
	cmd := exec.CommandContext(runCtx, "ssh", sshArgs...)
	out, err := cmd.CombinedOutput()
	if runCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		return string(out), fmt.Errorf("executor: ssh %s timeout %s", host, timeout)
	}
	return string(out), err
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
