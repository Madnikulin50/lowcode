# lowcode

Low-code платформа для построения CRM, бизнес-процессов и приложений на структурированных данных. Сочетает визуальное конструирование, мощную автоматизацию и встроенные AI-инструменты.

## Ключевые возможности

- **Конструктор данных и интерфейсов** — модули, страницы, блоки, диаграммы и карточки записей собираются без кода, с гибкими настройками отображения и прав доступа.
- **Автоматизация** — визуальные workflow и цепочки правил (rule chains) для оркестрации процессов, интеграций и бизнес-логики.
- **AI-агенты и ассистенты** — встроенные LLM-агенты для анализа данных, извлечения информации, генерации контента и выполнения действий по подтверждению.
- **RAG и поиск аномалий** — семантический поиск по документам и автоматическое выявление отклонений в данных.
- **Безопасность и аудит** — RBAC, маскирование секретов, история изменений записей, версионирование ресурсов и action log.
- **Интеграции** — REST API, MCP tools, webhooks, Kafka/RabbitMQ, email, внешние хранилища (S3, MinIO, NFS, SFTP) и специализированные агенты (CMDB, Backup, Invest).
- **Мультиязычность** — полная поддержка русского и английского языков интерфейса.

## Скриншоты

### Управление пространствами

![Пространства](.github/assets/screenshots/namespaces.png)

### Операционная сводка

![Дашборд](.github/assets/screenshots/dashboard.png)

### Реестр магазинов

![Записи](.github/assets/screenshots/stores.png)

### Карточка записи

![Карточка записи](.github/assets/screenshots/record.png)

### Конструктор страниц

![Конструктор страниц](.github/assets/screenshots/builder.png)

### Модули и поля

![Модули](.github/assets/screenshots/modules.png)

![Редактор модуля](.github/assets/screenshots/module-edit.png)

### Workflow и цепочки правил

![Процессы](.github/assets/screenshots/workflows.png)

![Цепочки правил](.github/assets/screenshots/rulechains.png)

![Редактор цепочки](.github/assets/screenshots/rulechain-edit.png)

## Быстрый старт

### Требования

- Docker и Docker Compose (для контейнерного запуска), либо
- Go 1.22+, Node.js 20+, PostgreSQL (для локальной разработки)

### Запуск через Docker

```bash
docker run -p 8080:8080 lowcode/lowcode:latest
```

### Локальная разработка

```bash
# Сервер
cd server && make build && ./bin/lowcode serve-api

# Webapp (в отдельном терминале)
cd client3/web/compose && yarn dev
```

Откройте `http://localhost:8080` и следуйте мастеру первоначальной настройки.

## Документация

- [Обзор документации](docs/README.md)
- [Архитектура](docs/architecture.md)
- [Разработка агентов](docs/agents.md)
- [REST API](docs/rest-api.md)
- [Развертывание](docs/deploy.md)

## Вклад в проект

Мы приветствуем вклад в развитие lowcode. Перед отправкой pull request ознакомьтесь с [CONTRIBUTING.md](CONTRIBUTING.md) и убедитесь, что сборка и тесты проходят локально.

## Лицензия

Проект распространяется под лицензией Apache-2.0. Подробности см. в файле [LICENSE](LICENSE).
