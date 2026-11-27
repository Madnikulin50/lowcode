# checkkit

Общие примитивы контент-проверок резервных копий для агентов `backup` и `backup-verify` (решение А4, ТЗ «Backup Verify» §5.1).

## Состав

| Файл | Что даёт |
|---|---|
| `scan.go` | Потоковая антивирусная проверка ClamAV (zINSTREAM по TCP/unix-сокету), fallback-эвристика по энтропии (вердикт всегда `unknown`, никогда `clean`), `ResolveScanner` — выбор живого ClamAV либо эвристики |
| `archive.go` | `ScanTarGz` — обход tar.gz по записям без распаковки на диск, агрегация «худшего» вердикта (`Rank`/`Worst`), ранний выход на `infected` |
| `doctype.go` | `ValidateDocument` — корректность Office (zip-контейнер + основные части + well-formed XML), PDF (сигнатура/trailer/startxref, число страниц), PNG/JPEG (полная декодируемость), TIFF (заголовок, цепочка IFD = число страниц, границы полос) |
| `sandbox.go` | `Sandbox` — изолированный запуск в Docker: `--rm --network none`, лимиты CPU/память, TTL, read-only mount staging в `/d` |
| `dumpcheck.go` | `PgValidate` (`pg_restore --list`), `MySQLValidate` (replay в одноразовый сервер + подсчёт пользовательских таблиц) через `Sandbox` |

## Использование

```go
sc := checkkit.ResolveScanner(os.Getenv("BV_CLAMAV_ADDR"), 256) // 256 МБ лимит на файл
res, err := checkkit.ScanTarGz(ctx, sc, archiveReader, func(name string) { log.Println("scanning", name) })
// res.Status: clean | infected | unknown

doc := checkkit.ValidateDocument("scan.pdf", r, 64<<20)
// doc.Valid / doc.Pages / doc.Detail

sb := &checkkit.Sandbox{DockerHost: os.Getenv("DOCKER_HOST"), Memory: "1g", CPUs: "1", TTL: 30 * time.Minute}
out, err := checkkit.PgValidate(ctx, sb, "/staging/dump.sql")
```

## Правило вердиктов

`unknown` (clamd недоступен, лимиты, ошибки чтения) никогда не приравнивается к `clean` — без сигнатур честно сказать «чисто» нельзя. Потребитель обязан трактовать `unknown` отдельно.

## Дорожная карта

- фаза 2: `qemu.go` (VM-учения Proxmox/VMware/Hyper-V: vzdump/vmdk/vhdx → qemu boot), MS SQL (`RESTORE VERIFYONLY`), Elastic (snapshot verify / restore в одноузловой контейнер);
- фаза 3: дополнительные СУБД по запросу.

## Тесты

`go test ./...` — юнит-тесты + интеграционный `TestSandboxIntegration` (docker; пропускается через `go test -short`, если docker недоступен).
