package checkkit

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Sandbox — исполнение команд в изолированном Docker-контейнере:
// --rm, --network none, лимиты ресурсов, read-only mount staging-каталога.
// Паттерн L2 верификации агента backup (agents/backup/agent/verify.go).
type Sandbox struct {
	DockerHost string        // если пусто — локальный docker
	Memory     string        // например "1g" (пусто — без лимита)
	CPUs       string        // например "1"
	TTL        time.Duration // авто-таймаут контейнера (0 — без)
}

// RunOpts — параметры одного запуска.
type RunOpts struct {
	Image    string   // обязательно
	Cmd      []string // команда после образа
	MountDir string   // хостовый каталог, монтируется в /d:ro (пусто — без mount)
	Env      []string // пары KEY=VAL через -e
	Args     []string // дополнительные docker run-аргументы (до образа)
}

// Available проверяет наличие docker CLI.
func (s *Sandbox) Available() bool {
	_, err := exec.LookPath("docker")
	return err == nil
}

// BuildRunArgs собирает аргументы docker run (вынесено для тестирования).
func (s *Sandbox) BuildRunArgs(o RunOpts) []string {
	args := []string{"run", "--rm", "--network", "none"}
	if s.Memory != "" {
		args = append(args, "--memory", s.Memory)
	}
	if s.CPUs != "" {
		args = append(args, "--cpus", s.CPUs)
	}
	if o.MountDir != "" {
		// Абсолютный путь: относительные -v docker разрешает относительно
		// демона, а не клиента.
		if abs, err := filepath.Abs(o.MountDir); err == nil {
			o.MountDir = abs
		}
		args = append(args, "-v", o.MountDir+":/d:ro")
	}
	for _, e := range o.Env {
		args = append(args, "-e", e)
	}
	args = append(args, o.Args...)
	args = append(args, o.Image)
	args = append(args, o.Cmd...)
	return args
}

// Run выполняет команду в контейнере и возвращает объединённый вывод.
// Контекст: внешний отменяет выполнение; TTL песочницы (если задан) дополняет
// его собственным дедлайном.
func (s *Sandbox) Run(ctx context.Context, o RunOpts) (string, error) {
	if strings.TrimSpace(o.Image) == "" {
		return "", fmt.Errorf("sandbox: image is required")
	}
	runCtx := ctx
	cancel := func() {}
	if s.TTL > 0 {
		runCtx, cancel = context.WithTimeout(ctx, s.TTL)
	}
	defer cancel()
	cmd := exec.CommandContext(runCtx, "docker", s.BuildRunArgs(o)...)
	if s.DockerHost != "" {
		cmd.Env = append(cmd.Environ(), "DOCKER_HOST="+s.DockerHost)
	}
	out, err := cmd.CombinedOutput()
	if runCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		return string(out), fmt.Errorf("sandbox: TTL %s exceeded", s.TTL)
	}
	return string(out), err
}
