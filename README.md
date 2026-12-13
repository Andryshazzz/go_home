1. Create the config files and fill in the values (the JWT access secret must be the same in both services):

   ```bash
   cp config/user.example.yaml config/user.yaml
   cp config/notification.example.yaml config/notification.yaml
   cp .env.docker.example .env.docker
   ```

   The JWT secret must be at least 32 bytes long. Each service has its own config file with only the sections it needs.

2. Start PostgreSQL and apply the migrations:

   ```bash
   make infra-up
   make migrate-up
   ```

3. Run the app:

   ```bash
   make run-user
   make run-notification
   ```

   The config path can be changed with a flag (defaults: `./config/user.yaml`, `./config/notification.yaml`):

   ```bash
   go run ./cmd/user-service -config ./config/user.yaml
   go run ./cmd/notification-service -config ./config/notification.yaml
   ```

   Docker image for a specific service: `docker build --build-arg SERVICE=notification-service .`

4. Linting

The project uses [golangci-lint](https://golangci-lint.run) v2 (config: `.golangci.yml`).

```bash
make lint
make lint-fix
make fmt
```

A pre-commit hook runs the linter before every commit. Install it once after cloning:

```bash
make install-hooks
```

The hooks live in `.githooks/`: `pre-commit` runs the linter, `pre-push` runs the tests.