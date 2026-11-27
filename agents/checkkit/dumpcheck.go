package checkkit

import (
	"context"
	"fmt"
	"path"
	"strings"
)

// Образы проверки дампов (фаза 1: PostgreSQL, MySQL; MS SQL/Elastic — фаза 2).
const (
	PgImage    = "postgres:16-alpine"
	MySQLImage = "mysql:8"
)

// pgListScript — pg_restore --list по дампу в /d; exit!=0 при битом дампе.
func pgListScript(base string) string {
	return fmt.Sprintf("pg_restore --list /d/%s > /tmp/l 2>/tmp/e || { cat /tmp/e; exit 1; }; wc -l < /tmp/l", shellescape(base))
}

// mysqlReplayScript — заливка дампа в свежий сервер и подсчёт таблиц.
// MySQL entrypoint ждёт готовности сервера до exec команды.
func mysqlReplayScript(base string) string {
	return fmt.Sprintf("mysql -h127.0.0.1 -uroot -p\"$MYSQL_ROOT_PASSWORD\" < /d/%s && mysql -h127.0.0.1 -uroot -p\"$MYSQL_ROOT_PASSWORD\" -N -e 'SELECT COUNT(*) FROM information_schema.tables WHERE table_schema NOT IN (\"mysql\",\"sys\",\"information_schema\",\"performance_schema\")'", shellescape(base))
}

// PgListScript — скрипт проверки pg-дампа (для drill-профилей поверх staged).
func PgListScript(base string) string { return pgListScript(base) }

// MySQLReplayScript — скрипт replay mysql-дампа с подсчётом таблиц.
func MySQLReplayScript(base string) string { return mysqlReplayScript(base) }

// shellescape оборачивает имя файла в одинарные кавычки (имена из копий
// могут содержать пробелы и прочее).
func shellescape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// PgValidate проверяет дамп PostgreSQL: pg_restore --list в throwaway-
// контейнере. Возвращает вывод (при ошибке — stdout+stderr) и ошибку.
// dumpPath — файл внутри sb.MountDir (виден в контейнере как /d/<base>).
func PgValidate(ctx context.Context, sb *Sandbox, dumpPath string) (string, error) {
	base := path.Base(dumpPath)
	out, err := sb.Run(ctx, RunOpts{
		Image: PgImage,
		Env:   []string{"POSTGRES_PASSWORD=postgres"},
		Cmd:   []string{"sh", "-c", pgListScript(base)},
	})
	return out, err
}

// MySQLValidate заливает дамп MySQL в одноразовый сервер и возвращает
// число пользовательских таблиц (парсинг первой строки вывода).
func MySQLValidate(ctx context.Context, sb *Sandbox, dumpPath, rootPassword string) (int, string, error) {
	if strings.TrimSpace(rootPassword) == "" {
		rootPassword = "rootroot"
	}
	base := path.Base(dumpPath)
	out, err := sb.Run(ctx, RunOpts{
		Image: MySQLImage,
		Env:   []string{"MYSQL_ROOT_PASSWORD=" + rootPassword},
		Cmd:   []string{"sh", "-c", mysqlReplayScript(base)},
	})
	if err != nil {
		return 0, out, err
	}
	tables := 0
	if _, serr := fmt.Sscanf(strings.TrimSpace(firstLine(out)), "%d", &tables); serr != nil {
		return 0, out, fmt.Errorf("mysql: parse table count: %v (output: %.200s)", serr, out)
	}
	return tables, out, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
