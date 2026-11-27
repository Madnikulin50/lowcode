package checkkit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
)

// MS SQL и Elastic — фаза 2 ТЗ (FR-3.5): MS SQL `RESTORE VERIFYONLY` в
// контейнере; Elastic — verify снапшота репозитория через REST и/или
// restore индекса в одноузловой контейнер с probe-запросом.

const (
	MSSQLImage = "mcr.microsoft.com/mssql/server:2022-latest"
	ESImage    = "docker.elastic.co/elasticsearch/elasticsearch:8.14.3"
)

// MSSQLVerifyScript — RESTORE VERIFYONLY по бэкапу в /d; SQL Server
// entrypoint ждёт готовности до exec команды.
func MSSQLVerifyScript(base string) string {
	return fmt.Sprintf(`/opt/mssql-tools18/bin/sqlcmd -S 127.0.0.1 -U sa -P "$MSSQL_SA_PASSWORD" -C -Q "RESTORE VERIFYONLY FROM DISK = N'/d/%s'" -l 60`, shellescape(base))
}

// MSSQLValidate проверяет бэкап MS SQL через RESTORE VERIFYONLY.
func MSSQLValidate(ctx context.Context, sb *Sandbox, dumpPath, saPassword string) (string, error) {
	if strings.TrimSpace(saPassword) == "" {
		saPassword = "Str0ngPa55w0rd!"
	}
	base := path.Base(dumpPath)
	return sb.Run(ctx, RunOpts{
		Image: MSSQLImage,
		Env:   []string{"ACCEPT_EULA=Y", "MSSQL_SA_PASSWORD=" + saPassword},
		Cmd:   []string{"sh", "-c", MSSQLVerifyScript(base)},
	})
}

// ElasticVerifyScript — restore индекса из снапшота-репозитория в /d
// (fs-репозиторий) и probe-запрос _count. Используется в контейнере
// одноузлового ES (xpack.security отключён в Env профиля).
func ElasticVerifyScript(repo, index string) string {
	if repo == "" {
		repo = "bvrepo"
	}
	return fmt.Sprintf(`set -e
es() { curl -sS -H 'Content-Type: application/json' "$@"; }
for i in $(seq 1 60); do
  code=$(curl -sS -o /dev/null -w '%%{http_code}' http://127.0.0.1:9200/ 2>/dev/null || true)
  [ "$code" = 200 ] && break
  sleep 2
done
es -X PUT http://127.0.0.1:9200/_snapshot/%s -d '{"type":"fs","settings":{"location":"/d"}}' >/dev/null || true
es -X POST http://127.0.0.1:9200/_snapshot/%s/*/_restore -d '{"indices":"%s"}' >/dev/null || true
sleep 3
es http://127.0.0.1:9200/%s/_count | grep -o '"count":[0-9]*'`, shellescape(repo), shellescape(repo), shellescape(index), shellescape(index))
}

// ElasticCountScript — лёгкий probe по уже поднятому кластеру.
func ElasticCountScript(index string) string {
	return fmt.Sprintf(`curl -sS http://127.0.0.1:9200/%s/_count | grep -o '"count":[0-9]*'`, shellescape(index))
}

// ElasticVerify проверяет снапшот репозитория (verify API) по адресу ES.
// Опционально: restore индекса и возврат числа документов.
type ElasticVerifyResult struct {
	OK           bool   `json:"ok"`
	FailedShards int    `json:"failedShards"`
	DocCount     int64  `json:"docCount,omitempty"`
	Raw          string `json:"raw,omitempty"`
}

func ElasticVerify(ctx context.Context, esURL, repo, snapshot string, restoreIndex string) (*ElasticVerifyResult, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	res := &ElasticVerifyResult{}
	verifyURL := fmt.Sprintf("%s/_snapshot/%s/%s/_verify", strings.TrimRight(esURL, "/"), repo, snapshot)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, verifyURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("elastic verify: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("elastic verify: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Shards struct {
			Failed int `json:"failed"`
		} `json:"shards"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&out); err != nil {
		return nil, fmt.Errorf("elastic verify decode: %w", err)
	}
	res.FailedShards = out.Shards.Failed
	res.OK = out.Shards.Failed == 0
	res.Raw = truncateStr(string(body), 4<<10)
	if restoreIndex != "" {
		n, err := elasticRestoreCount(ctx, client, esURL, repo, snapshot, restoreIndex)
		if err != nil {
			return res, err
		}
		res.DocCount = n
	}
	return res, nil
}

func elasticRestoreCount(ctx context.Context, client *http.Client, esURL, repo, snapshot, index string) (int64, error) {
	base := strings.TrimRight(esURL, "/")
	restore := fmt.Sprintf(`{"indices":"%s"}`, index)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("%s/_snapshot/%s/%s/_restore", base, repo, snapshot), strings.NewReader(restore))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusConflict {
		return 0, fmt.Errorf("elastic restore: HTTP %d", resp.StatusCode)
	}
	// Даём индексу время подняться, затем _count.
	deadline := time.Now().Add(60 * time.Second)
	var count int64
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(2 * time.Second):
		}
		r2, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/%s/_count", base, index), nil)
		if err != nil {
			return 0, err
		}
		resp2, err := client.Do(r2)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp2.Body, 1<<20))
		resp2.Body.Close()
		if resp2.StatusCode != http.StatusOK {
			continue
		}
		var out struct {
			Count int64 `json:"count"`
		}
		if json.Unmarshal(body, &out) == nil {
			count = out.Count
			break
		}
	}
	return count, nil
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
