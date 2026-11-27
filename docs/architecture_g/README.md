# Architecture — PnP-Lowcode Platform

Open-source low-code platform for CRM, business process automation, and structured data applications.
Fork of Corteza maintained by Planet Crust.

## C4 Model Diagrams

### Level 1: System Context

**File:** [`c4-c1-system-context.puml`](c4-c1-system-context.puml)

Описывает систему целиком и её взаимодействие с внешним миром.

| Element | Type | Description |
|---------|------|-------------|
| **PnP-Lowcode Platform** | System | Go-монолит + 7 Vue 3 SPA, low-code платформа |
| **Пользователь** | Person | End-user, работает с записями, страницами, отчётами |
| **Администратор** | Person | Управляет пользователями, ролями, системой |
| **Бизнес-аналитик** | Person | Конструирует модули, страницы, чарты без кода |
| **AI Agent** | Person | Запускает воркфлоу с AI-шагами |
| **PostgreSQL** | External System | Основное хранилище данных |
| **MinIO / S3** | External System | Object storage для вложений и бэкапов |
| **RabbitMQ / Kafka** | External System | Message broker для асинхронных событий |
| **Ollama** | External System | LLM inference server (`:11434`) |
| **SMTP** | External System | Email relay |
| **OIDC / OAuth2** | External System | Identity provider (SSO, SAML, SCIM) |
| **Sentry** | External System | Error tracking |
| **Google Chrome** | External System | Headless browser для экспорта в PDF/XLSX/PPTX |

### Level 2: Containers

**File:** [`c4-c2-containers.puml`](c4-c2-containers.puml)

Описывает технологический стек и протоколы связи между контейнерами.

| Container | Tech | Protocol | Purpose |
|-----------|------|----------|---------|
| **one** | Vue 3 + Vite + Pinia | HTTP/REST | Main user portal |
| **compose** | Vue 3 + Vite + Pinia | HTTP/REST + MCP | Low-code builder |
| **admin** | Vue 3 + Vite + Pinia | HTTP/REST | Admin panel |
| **workflow** | Vue 3 + Vite + Pinia | HTTP/REST + SSE | Workflow designer |
| **reporter** | Vue 3 + Vite + Pinia | HTTP/REST | Report generation |
| **privacy** | Vue 3 + Vite + Pinia | HTTP/REST | GDPR / Data Privacy |
| **discovery** | Vue 3 + Vite + Pinia | HTTP/REST | Semantic search |
| **PnP-Lowcode Server** | Go 1.26 + go-chi/chi v5 | HTTP/REST + WebSocket | Core monolith |
| **backup-agent** | Go `:8087` | REST API | Бэкапы (restic/kopia/tar) |
| **cmdb-agent** | Go `:8085` | REST API | CMDB, asset discovery |
| **invest-agent** | Go `:8086` | REST API | Investment EVM |
| **calc-evm-agent** | Go `:8088` | REST API | EVM расчёты |
| **scan-cidr-agent** | Go `:8089` | REST API | CIDR scanning |
| **PostgreSQL** | RDBMS | TCP 5432 | Primary data store |
| **MinIO** | Object Storage | HTTP S3 API | Attachments, backups |
| **RabbitMQ / Kafka** | Message Broker | AMQP / Kafka | Async events |
| **Ollama** | LLM | HTTP `:11434` | AI inference |

### Level 3: Components

#### Part 1: Core & Compose

**File:** [`c4-c3-server-components-1.puml`](c4-c3-server-components-1.puml)

Основные модули сервера: System, Auth, Compose (low-code engine), infrastructure layer.

#### Part 2: Automation & Anomaly

**File:** [`c4-c3-server-components-2.puml`](c4-c3-server-components-2.puml)

Automation (workflow engine, AI steps, prompt library, skills), Anomaly (detection, risk engine), Discovery (vector search), Federation.

#### Web App Components

**File:** [`c4-c3-webapp-components.puml`](c4-c3-webapp-components.puml)

Компоненты Vue 3 SPA и shared library (`corteza-lib/vue`).

## Technology Stack

| Layer | Technology |
|-------|------------|
| Backend | Go 1.26, go-chi/chi v5 |
| Frontend | Vue 3 (Composition API, `<script setup>`), Vite, Pinia |
| CSS | Bootstrap 5 (native), SCSS (dart-sass v2) |
| Database | PostgreSQL (primary), MySQL, MSSQL, SQLite, ClickHouse |
| ORM | goqu/v9 (custom fork) + sqlx |
| Auth | OAuth2 v4, OIDC, SAML 2.0, SCIM 2.0, JWT |
| Expression Engine | Goja (JS runtime), gval (custom fork), gonja |
| PDF/Excel | ledongthuc/pdf, go-pdf/fpdf, excelize/v2, chromedp |
| Object Storage | minio-go/v6 |
| Logging | Uber zap |
| Monitoring | Sentry, Prometheus |
| AI | Ollama + cloudwego/eino-ext, MCP (mcp-go) |
| Messaging | RabbitMQ (AMQP), Kafka |
| gRPC | google.golang.org/grpc (Corredor) |
| WebSocket | gorilla/websocket |

## Architecture Style

**Modular monolith** — Go server содержит все доменные модули в одном процессе,
с отдельными контейнерами для agent-сервисов (backup, cmdb, invest, calc-evm, scan-cidr).

## Key Patterns

1. **HTTP REST** — primary communication (webapps ↔ server, agents ↔ server)
2. **WebSocket** — real-time updates (`/api/websocket`)
3. **SSE** — streaming for AI tools, workflow tests, prompt evaluation
4. **gRPC** — Corredor sandboxed code execution
5. **In-memory eventbus** — pub/sub for workflow triggers (constraint-based)
6. **Messagebus** — queue-based async messaging (RabbitMQ/Kafka)
7. **RBAC** — fine-grained role-based access with function expressions
8. **Versioning** — all major resources support version history with rollback
9. **Session persistence** — workflow sessions survive server restarts
10. **Code generation** — YAML definitions → Go code (`make codegen`, `make codegen-legacy`)

## Rendering

PlantUML diagrams can be rendered with:

```bash
# Install PlantUML if not installed
# Ubuntu/Debian: sudo apt install plantuml
# macOS: brew install plantuml

# Render all diagrams
for f in docs/architecture_g/*.puml; do
  plantuml -tpng "$f"
  plantuml -tsvg "$f"
done
```

Or use VS Code extensions:
- **PlantUML** by jebbs
- **PlantUML Preview** by C4nY1
