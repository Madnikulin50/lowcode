package checkkit

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// VM-учения (фаза 2, DRL-3..5): vzdump-архив Proxmox читается нативно
// (tar.gz с дисками и конфигом), vmdk/vhdx конвертируются через qemu-img,
// загрузка — qemu-kvm без сетевых устройств с ожиданием маркера ОС
// (serial-лог / QGA). Требует /dev/kvm на хосте (NFR фазы 2).

// VMSandbox — параметры VM-песочницы.
type VMSandbox struct {
	QemuBin   string        // default "qemu-system-x86_64"
	QemuImg   string        // default "qemu-img"
	TTL       time.Duration // лимит ожидания маркера
	MemoryMB  int           // default 1024
	SMP       int           // default 1
	EnableKVM bool          // /dev/kvm; без него — tcg (медленно)
}

func (v *VMSandbox) qemu() string {
	if v.QemuBin != "" {
		return v.QemuBin
	}
	return "qemu-system-x86_64"
}

func (v *VMSandbox) qemuImg() string {
	if v.QemuImg != "" {
		return v.QemuImg
	}
	return "qemu-img"
}

// Available проверяет наличие qemu.
func (v *VMSandbox) Available() bool {
	_, err := exec.LookPath(v.qemu())
	return err == nil
}

// BootImage — загрузка образа в qemu и ожидание маркера в serial-логе.
// Без сети (-nic none), без монтирования хостовых путей, -snapshot (бэкап
// образа не изменяется). Возвращает serial-лог (доказательство).
func (v *VMSandbox) BootImage(ctx context.Context, imagePath, format, marker string) (string, error) {
	if strings.TrimSpace(marker) == "" {
		return "", fmt.Errorf("qemu: boot marker is required (guest signal)")
	}
	if !v.Available() {
		return "", fmt.Errorf("qemu: %s not found", v.qemu())
	}
	ttl := v.TTL
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	mem := v.MemoryMB
	if mem <= 0 {
		mem = 1024
	}
	smp := v.SMP
	if smp <= 0 {
		smp = 1
	}
	runCtx, cancel := context.WithTimeout(ctx, ttl)
	defer cancel()

	serial, err := os.CreateTemp("", "bv-qemu-serial-*.log")
	if err != nil {
		return "", err
	}
	defer os.Remove(serial.Name())

	args := v.buildArgs(imagePath, format, serial.Name(), mem, smp)
	cmd := exec.CommandContext(runCtx, v.qemu(), args...)
	cmd.Dir = filepath.Dir(imagePath)
	if out, err := cmd.CombinedOutput(); err != nil && runCtx.Err() == nil {
		return string(out), fmt.Errorf("qemu: %v: %s", err, strings.TrimSpace(string(out)))
	}
	log, _ := os.ReadFile(serial.Name())
	if runCtx.Err() == context.DeadlineExceeded {
		return string(log), fmt.Errorf("qemu: marker %q not seen within %s", marker, ttl)
	}
	if !strings.Contains(string(log), marker) {
		return string(log), fmt.Errorf("qemu: marker %q not found in serial log", marker)
	}
	return string(log), nil
}

// BuildArgs собирает аргументы qemu (вынесено для тестирования).
func (v *VMSandbox) BuildArgs(imagePath, format, serialLog string) []string {
	mem := v.MemoryMB
	if mem <= 0 {
		mem = 1024
	}
	smp := v.SMP
	if smp <= 0 {
		smp = 1
	}
	return v.buildArgs(imagePath, format, serialLog, mem, smp)
}

func (v *VMSandbox) buildArgs(imagePath, format, serialLog string, mem, smp int) []string {
	args := []string{
		"-m", fmt.Sprintf("%d", mem),
		"-smp", fmt.Sprintf("%d", smp),
		"-nic", "none",
		"-display", "none",
		"-serial", "file:" + serialLog,
		"-snapshot",
	}
	if v.EnableKVM {
		args = append(args, "-enable-kvm", "-cpu", "host")
	} else {
		args = append(args, "-cpu", "max")
	}
	if format != "" {
		args = append(args, "-drive", fmt.Sprintf("file=%s,format=%s,if=virtio", imagePath, format))
	} else {
		args = append(args, "-drive", fmt.Sprintf("file=%s,if=virtio", imagePath))
	}
	return args
}

// ConvertImage приводит vmdk/vhdx/vdi к qcow2 (qemu-img convert).
func (v *VMSandbox) ConvertImage(ctx context.Context, src, dstFormat string) (string, error) {
	if _, err := exec.LookPath(v.qemuImg()); err != nil {
		return "", fmt.Errorf("qemu-img not found: %w", err)
	}
	dst := strings.TrimSuffix(src, filepath.Ext(src)) + "." + dstFormat
	cmd := exec.CommandContext(ctx, v.qemuImg(), "convert", "-O", dstFormat, src, dst)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("qemu-img convert: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return dst, nil
}
