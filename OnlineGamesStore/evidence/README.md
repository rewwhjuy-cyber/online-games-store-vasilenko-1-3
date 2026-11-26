# Доказательства тестирования

Сюда следует сохранить реальные stdout/stderr команд и HTTP-ответы:

```bash
go mod tidy
go mod verify
go fmt ./...
go vet ./...
go test ./...
go test -race ./...
go build ./...
```

Интеграционные тесты запускаются только на отдельной БД, имя которой содержит `test`:

```bash
TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/online_games_store_test?sslmode=disable' go test ./internal/httpapi -run PostgreSQL -v
```

Не сохраняйте `.env`, пароли, access JWT или refresh token. Пустая папка доказательств не означает, что тесты прошли.
