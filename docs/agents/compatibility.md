# Совместимость платформы и агентов

Платформа декларирует минимально требуемые версии агентов (FR-007, specs/006-agents-external-repos). Runtime-проверки не выполняются: платформа определяет возможности агента динамически через `GET /api/meta`, отсутствие операции обрабатывается штатно. Эта матрица обновляется в том же изменении платформы, которое начинает требовать новую возможность агента.

Код агентов живёт в отдельных репозиториях `github.com/Madnikulin50/pnp-*` (см. AGENTS.md, раздел «Репозитории агентов»). Образы публикуются в `docker.io/madnikulin50/pnp-*`.

## Минимальные версии (по состоянию на 2026-12-18)

| Агент | Минимальная версия | Примечание |
|-------|--------------------|------------|
| pnp-backup | >= 1.0.0 | backup_audit (async, findings потоково) требует 1.0.0 |
| pnp-backup-verify | >= 1.0.0 | restore drills L1/L2 |
| pnp-cmdb | >= 1.0.0 | cmdb_scan |
| pnp-invest | >= 1.0.0 | invest_evm (через pnp-calc-evm >= 1.0.0) |
| pnp-pto | >= 1.0.0 | комплекты ПД→ВОР, очередь inzh.* |
| pnp-stroykontrol | >= 1.0.0 | skills в `skills/` |
| pnp-checkkit | >= 1.0.0 | библиотека; потребляется backup-verify/calc-evm |
| pnp-calc-evm | >= 1.0.0 | сервис EVM; зависит от pnp-checkkit >= 1.0.0 |
| pnp-scan-cidr | >= 1.0.0 | сервис сканирования сети |
| pnp-syslog | >= 1.0.0 | journald→Kafka (specs/004-syslog-analysis) |
| pnp-compose-dspm | — | пакет провижининга, версии по тегам пакета |
| pnp-compose-faris | — | пакет провижининга |

## Правила обновления

1. Платформе нужна новая возможность агента → обновляется строка агента в этой таблице в том же коммите/PR, что и код платформы.
2. Релиз агента не требует изменений в платформе, пока совместимость сохраняется (semver: минор/патч обратно совместимы).
3. Breaking-изменение агента (мажор) → отдельное решение по миграции, платформа и агент не разъезжаются в разных релизах.

## Проверка разрешений вызова (permit)

Локальная разработка (go.work с `pnp-agent-sdk` из ветки permit): middleware
`license_lease.go` доступен начиная с локального коммита ветки; опубликованный
semver-тег будет зафиксирован здесь после релизного гейта (specs/010 US3,
задачи us3_rel_*). До публикации режим `AGENT_LICENSE_REQUIRED=true` на
стендах не включать.

## Фактически опубликованные версии с поддержкой permit (2027-01-01)

Релизный пакет US3 опубликован и проверен (теги на GitHub, образы в
`docker.io/madnikulin50/pnp-*:<imageTag>`):

| Компонент | git тег | Docker образ | Проверено |
|-----------|---------|--------------|-----------|
| pnp-agent-sdk | `v1.1.0` | — (библиотека) | `go mod download`, GitHub Release |
| pnp-backup | `v1.1.0` | `madnikulin50/pnp-backup:1.1.0` | manifest inspect |
| pnp-cmdb | `v1.1.0` | `madnikulin50/pnp-cmdb:1.1.0` | manifest inspect |
| pnp-invest | `v1.1.0` | `madnikulin50/pnp-invest:1.1.0` | manifest inspect |
| pnp-pto | `v1.1.0` | `madnikulin50/pnp-pto:1.1.0` | manifest inspect |
| pnp-calc-evm | `v1.1.0` | `madnikulin50/pnp-calc-evm:1.1.0` | manifest inspect |
| pnp-scan-cidr | `v1.1.0` | `madnikulin50/pnp-scan-cidr:1.1.0` | manifest inspect |

Правила совместимости режима permit:

1. **Дефолт (`AGENT_LICENSE_REQUIRED` не задан/false)** — работают все ранее
   выпущенные версии (таблица «Минимальные версии» выше не меняется):
   платформа ставит `X-License-Lease` при наличии грантов, агент заголовок
   игнорирует. Обновление образов не требуется.
2. **Коммерческий профиль (`AGENT_LICENSE_REQUIRED=true`)** — требует образов
   из таблицы выше (SDK `v1.1.0` внутри): агент начинает отклонять вызовы без
   валидного permit (прямые вызовы в обход платформы → 403
   `license_lease_required`, 0 вызовов бизнес-обработчика). Устаревший образ
   без поддержки permit помечается в админке `leaseSupport != "supported"`
   и не должен считаться защищённым.
3. Общий секрет `AGENT_SHARED_SECRET` (или `LICENSE_LEASE_SECRET` агента)
   обязан совпадать с секретом платформы — иначе probe показывает
   `secret_or_time_mismatch`, а вызовы отклоняются с `license_lease_invalid`.
4. pnp-backup-verify, pnp-stroykontrol, pnp-syslog, пакеты compose-* в релиз
   US3 не входили: для permit-профиля их образы обновляются отдельным релизом
   по мере необходимости (SDK-only агенты получают проверку штатным mountAPI
   после своего bump на `pnp-agent-sdk v1.1.0`).
