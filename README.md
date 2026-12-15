1. Create the config files and fill in the values (the JWT access secret must be the same in both services):

   ```bash
   cp config/user.example.yaml config/user.yaml
   cp config/notification.example.yaml config/notification.yaml
   cp .env.docker.example .env.docker
   ```

   The JWT secret must be at least 32 bytes long, and so must `internal.service_token` in the notification config. Each service has its own config file with only the sections it needs.

2. Start PostgreSQL and apply the migrations:

   ```bash
   make infra-up
   make migrate-up
   ```

3. Run the services. Each command blocks, so start every one in **its own terminal**:

   ```bash
   # terminal 1: user service (HTTP API, :8080)
   make run-user
   ```

   ```bash
   # terminal 2: notification service (WebSocket, :8081)
   make run-notification
   ```

   The config path can be changed with a flag (defaults: `./config/user.yaml`, `./config/notification.yaml`):

   ```bash
   go run ./cmd/user-service -config ./config/user.yaml
   go run ./cmd/notification-service -config ./config/notification.yaml
   ```

   Docker image for a specific service: `docker build --build-arg SERVICE=notification-service .`

4. Check the notifications

   The user service publishes a `transfer.completed` event to Kafka after every transfer, and the notification
   service pushes it over WebSocket to **both** participants: the sender (A) and the recipient (B).

   Notification service endpoint: `ws://localhost:8081/ws`. Authenticate with the user's access token (the same JWT
   the user service issues), either as the `Authorization: Bearer <token>` header or, for clients that cannot set
   headers (e.g. browsers), as the `?token=<token>` query parameter. A missing or invalid token is rejected with 401.
   A user may open several connections; every one of them receives the message.

   Prometheus metrics are exposed at `http://localhost:8081/metrics`; the `notification_websocket_connections` gauge shows the number of open WebSocket connections.

   Each message is a JSON text frame:

   ```json
   {"type":"notification","message":"You received 20.51","created_at":"2026-12-15T04:00:00Z"}
   ```

   | Participant | Message             |
   |-------------|---------------------|
   | B (recipient) | `You received 20.51` |
   | A (sender)    | `You sent 20.51`     |

5. Linting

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