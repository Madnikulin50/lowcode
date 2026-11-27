// Package filecloud — файловые облака (фаза 3): Nextcloud/Owncloud/Р7-Диск
// через WebDAV (PROPFIND/GET, read-only). Яндекс 360 для бизнеса имеет
// собственный REST — настраивается шаблонами эндпоинтов в записи system;
// до их заполнения коннектор честно сообщает об этом.
package filecloud

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/agents/backup-verify/connector"
)

// Config подключения. Пароль — только из vault/env (А2), не из Compose.
type Config struct {
	Vendor   string // nextcloud | owncloud | r7disk | yandex360
	BaseURL  string // WebDAV root, напр. https://cloud/remote.php/dav/files/<user>/
	Token    string
	Username string
	Password string
	Insecure bool
	Timeout  time.Duration
}

// FileCloud — read-only WebDAV-клиент облачного хранилища.
type FileCloud struct {
	cfg    Config
	client *http.Client
}

func New(cfg Config) (*FileCloud, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, fmt.Errorf("filecloud: BaseURL is required")
	}
	if strings.EqualFold(cfg.Vendor, "yandex360") {
		return nil, fmt.Errorf("filecloud: yandex360 requires REST endpoint templates in system record (survey pending); use WebDAV vendors (nextcloud/owncloud/r7disk)")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &FileCloud{cfg: cfg, client: &http.Client{Timeout: timeout, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: cfg.Insecure}, //nolint:gosec // per-system настройка
	}}}, nil
}

func (f *FileCloud) Modes() []connector.AccessMode { return []connector.AccessMode{connector.ModeAPI} }

func (f *FileCloud) auth(req *http.Request) {
	if f.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+f.cfg.Token)
	} else if f.cfg.Username != "" || f.cfg.Password != "" {
		req.SetBasicAuth(f.cfg.Username, f.cfg.Password)
	}
}

func (f *FileCloud) do(ctx context.Context, method, uri, depth string, out any) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, uri, nil)
	if err != nil {
		return nil, err
	}
	f.auth(req)
	if depth != "" {
		req.Header.Set("Depth", depth)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("filecloud: %s %s: HTTP %d: %s", method, uri, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out != nil {
		if err := xml.NewDecoder(resp.Body).Decode(out); err != nil {
			resp.Body.Close()
			return nil, fmt.Errorf("filecloud: decode: %w", err)
		}
	} else {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	}
	resp.Body.Close()
	return resp, nil
}

// Test — доступность и права: PROPFIND на корень.
func (f *FileCloud) Test(ctx context.Context, mode connector.AccessMode) error {
	if mode != connector.ModeAPI {
		return fmt.Errorf("filecloud: mode %q not supported", mode)
	}
	_, err := f.do(ctx, "PROPFIND", strings.TrimRight(f.cfg.BaseURL, "/")+"/", "0", &multistatus{})
	return err
}

// WebDAV multistatus (RFC 4918, подмножество).
type multistatus struct {
	Responses []struct {
		Href  string `xml:"href"`
		Props []struct {
			Inner []struct {
				IsCollection string `xml:"iscollection"`
				Size         int64  `xml:"getcontentlength"`
			} `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

func (m *multistatus) info(i int) (isCollection bool, size int64) {
	if i < 0 || i >= len(m.Responses) || len(m.Responses[i].Props) == 0 {
		return false, 0
	}
	p := m.Responses[i].Props[0].Inner[0]
	return strings.TrimSpace(p.IsCollection) == "1" || strings.TrimSpace(p.IsCollection) == "true", p.Size
}

// list возвращает дочерние объекты каталога (по base-имени и относительному пути).
func (f *FileCloud) list(ctx context.Context, dir string) ([]connector.Object, error) {
	base := strings.TrimRight(f.cfg.BaseURL, "/")
	uri := base + "/"
	if dir != "" && dir != "/" {
		uri = base + "/" + strings.TrimPrefix(dir, "/")
	}
	var ms multistatus
	if _, err := f.do(ctx, "PROPFIND", uri, "1", &ms); err != nil {
		return nil, err
	}
	var out []connector.Object
	baseName := path.Base(strings.TrimRight(uri, "/"))
	for i, r := range ms.Responses {
		href, err := url.PathUnescape(r.Href)
		if err != nil {
			href = r.Href
		}
		trimmed := strings.TrimRight(href, "/")
		name := path.Base(trimmed)
		// Сам каталог — первый ответ; пропускаем его.
		if i == 0 || name == "" || name == baseName && i == 0 {
			continue
		}
		isCol, size := ms.info(i)
		if !isCol && strings.HasSuffix(r.Href, "/") {
			isCol = true
		}
		kind := "share"
		if isCol {
			kind = "fileset"
		}
		rel := strings.Trim(strings.TrimPrefix(trimmed, strings.TrimRight(uri, "/")), "/")
		out = append(out, connector.Object{
			ExternalID: rel,
			Name:       name,
			Kind:       kind,
			LastSnapshot: connector.Snapshot{
				ExternalID: rel,
				SizeBytes:  size,
			},
		})
	}
	return out, nil
}

// Discover — корневые папки/файлы облака как объекты защиты.
func (f *FileCloud) Discover(ctx context.Context, mode connector.AccessMode) ([]connector.Object, error) {
	return f.list(ctx, "")
}

func (f *FileCloud) ListSnapshots(ctx context.Context, mode connector.AccessMode, extID string) ([]connector.Snapshot, error) {
	entries, err := f.list(ctx, path.Dir(extID))
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.ExternalID == extID || e.Name == path.Base(extID) {
			return []connector.Snapshot{{ExternalID: extID, SizeBytes: e.LastSnapshot.SizeBytes}}, nil
		}
	}
	return nil, fmt.Errorf("filecloud: %s not found", extID)
}

// Open скачивает файл потоком (GET).
func (f *FileCloud) Open(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, filePath string) (io.ReadCloser, int64, error) {
	uri := strings.TrimRight(f.cfg.BaseURL, "/") + "/" + strings.TrimPrefix(filePath, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, 0, err
	}
	f.auth(req)
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, 0, fmt.Errorf("filecloud: %s not found", filePath)
		}
		return nil, 0, fmt.Errorf("filecloud: GET %s: HTTP %d: %s", filePath, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return resp.Body, parseLen(resp.Header.Get("Content-Length")), nil
}

// Stage скачивает выбранные файлы в dest (плоско по base-имени, лимиты,
// rate limits — семафор на уровне агента, NFR-11).
func (f *FileCloud) Stage(ctx context.Context, mode connector.AccessMode, snap connector.Snapshot, dest string, sel connector.Selector) error {
	entries, err := f.list(ctx, snap.ExternalID)
	if err != nil {
		return err
	}
	var files, total int64
	for _, e := range entries {
		if sel.MaxFiles > 0 && files >= int64(sel.MaxFiles) {
			return connector.ErrSelectorLimit
		}
		if e.Kind == "fileset" {
			continue // вложенные каталоги — следующая итерация
		}
		rc, size, err := f.Open(ctx, mode, snap, path.Join(snap.ExternalID, e.Name))
		if err != nil {
			continue
		}
		if sel.MaxBytes > 0 && total+size > sel.MaxBytes {
			rc.Close()
			return connector.ErrSelectorLimit
		}
		out, err := os.Create(dest + "/" + e.Name)
		if err != nil {
			rc.Close()
			return err
		}
		n, err := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if err != nil {
			return err
		}
		files++
		total += n
	}
	return nil
}

func (f *FileCloud) ExportImage(ctx context.Context, snap connector.Snapshot, dest string) (string, string, error) {
	return "", "", fmt.Errorf("filecloud: ExportImage not applicable")
}

func parseLen(s string) int64 {
	var n int64
	fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n
}
