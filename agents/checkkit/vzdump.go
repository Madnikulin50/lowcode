package checkkit

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Vzdump — архивы Proxmox vzdump (фаза 2, DRL-3): tar.gz с образами дисков
// (qcow2/raw) и qemu-server.conf. .vma.zst требует zstd на хосте — иначе
// честная ошибка.

// IsVzdumpArchive определяет vzdump по имени.
func IsVzdumpArchive(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".vma") || strings.HasSuffix(n, ".vma.gz") ||
		strings.HasSuffix(n, ".vma.zst") || strings.HasSuffix(n, ".vma.zst.gz") ||
		strings.Contains(n, "vzdump")
}

// VzdumpExtractImage извлекает из vzdump-архива первый образ диска
// (qcow2/raw) и конфиг; возвращает путь к образу и его формат.
func VzdumpExtractImage(archivePath, dest string) (string, string, error) {
	n := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(n, ".vma.zst"), strings.HasSuffix(n, ".vma.zst.gz"), strings.HasSuffix(n, ".vma"):
		return extractVMA(archivePath, dest)
	}
	return extractTarGzImage(archivePath, dest)
}

// extractVMA: vzdump VMA — распаковка через zstd (если есть) внешним
// бинарником, далее VMA-контейнер не парсим: отдаём распакованный файл
// только если это уже образ диска.
func extractVMA(archivePath, dest string) (string, string, error) {
	if _, err := exec.LookPath("zstd"); err != nil {
		return "", "", fmt.Errorf("vzdump: .vma(.zst) requires zstd binary on agent host")
	}
	out := filepath.Join(dest, strings.TrimSuffix(strings.TrimSuffix(filepath.Base(archivePath), ".gz"), ".zst"))
	var cmd *exec.Cmd
	if strings.HasSuffix(n2(archivePath), ".gz") {
		cmd = exec.Command("bash", "-c", fmt.Sprintf("zstd -dc %q | gzip -dc > %q", archivePath, out))
	} else {
		cmd = exec.Command("zstd", "-dc", archivePath)
		f, err := os.Create(out)
		if err != nil {
			return "", "", err
		}
		cmd.Stdout = f
		defer f.Close()
	}
	if o, err := cmd.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("vzdump: zstd: %v: %s", err, strings.TrimSpace(string(o)))
	}
	if format := imageFormat(out); format != "" {
		return out, format, nil
	}
	return "", "", fmt.Errorf("vzdump: VMA container parsed to unsupported image %s (extract disks on Proxmox host)", filepath.Base(out))
}

func n2(s string) string { return strings.ToLower(s) }

func extractTarGzImage(archivePath, dest string) (string, string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", "", fmt.Errorf("vzdump: gunzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var imagePath, format string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", fmt.Errorf("vzdump: tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if format = imageFormat(base); imagePath == "" && format != "" {
			target := filepath.Join(dest, base)
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return "", "", err
			}
			out, err := os.Create(target)
			if err != nil {
				return "", "", err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return "", "", err
			}
			out.Close()
			imagePath, format = target, format
			continue
		}
		// qemu-server.conf — полезен для будущих проверок, сохраняем.
		if base == "qemu-server.conf" || base == "pct.conf" {
			target := filepath.Join(dest, base)
			out, err := os.Create(target)
			if err != nil {
				return "", "", err
			}
			io.Copy(out, tr)
			out.Close()
		}
	}
	if imagePath == "" {
		return "", "", fmt.Errorf("vzdump: no disk image (qcow2/raw) found in %s", filepath.Base(archivePath))
	}
	return imagePath, format, nil
}

func imageFormat(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".qcow2"):
		return "qcow2"
	case strings.HasSuffix(n, ".raw"), strings.HasSuffix(n, ".img"):
		return "raw"
	case strings.HasSuffix(n, ".vmdk"):
		return "vmdk"
	case strings.HasSuffix(n, ".vhdx"), strings.HasSuffix(n, ".vhd"):
		return "vhd"
	}
	return ""
}
