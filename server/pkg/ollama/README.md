# pkg/ollama

Минимальный форк `github.com/eino-contrib/ollama` v0.1.0: только пакеты, нужные `api`
(`api`, `auth`, `envconfig`, `format`, `types`, `version`). Подключён через `replace` в `server/go.mod`.

## Локальные патчи относительно upstream

- `api/client.go`, `Client.stream`: возвращает `scanner.Err()` вместо `nil`, чтобы обрыв
  потока посреди ответа (unexpected EOF) не считался успешным завершением. См. `specs/005-ollama-pool`.

При обновлении upstream нужно перенести эти патчи заново.
