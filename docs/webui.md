# Bosun WebUI

The Bosun WebUI provides a browser-based dashboard for monitoring and controlling your Bosun GitOps daemon.

## Features

- **Dashboard**: Real-time status of daemon health, state, and next scheduled poll
- **Container List**: View all managed containers with health badges and status
- **Container Actions**: Restart containers directly from the UI
- **Log Viewer**: View container logs with configurable line count
- **Manual Trigger**: Trigger reconciliation on demand
- **Dark Mode**: System-aware theme with manual toggle
- **Offline Detection**: Banner notification when daemon is unreachable
- **Authentication Errors**: Banner and `Unauthorized` badge when the API answers 401 or 403

## Quick Start

### Using Docker Compose

```yaml
services:
  webui:
    image: ghcr.io/cameronsjo/bosun-webui:latest
    ports:
      - "8080:8080"
    environment:
      - BOSUN_API_URL=http://bosun:9090
      - BOSUN_BEARER_TOKEN=your-token-here
```

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `BOSUN_API_URL` | `http://bosun:9090` | URL of the Bosun daemon API |
| `BOSUN_BEARER_TOKEN` | (empty) | Bearer token for API authentication |

## Deployment Options

### Standalone Container

```bash
docker run -d \
  --name bosun-webui \
  -p 8080:8080 \
  -e BOSUN_API_URL=http://your-bosun-host:9090 \
  -e BOSUN_BEARER_TOKEN=your-token \
  ghcr.io/cameronsjo/bosun-webui:latest
```

### With Traefik

The WebUI works seamlessly behind Traefik. Add labels to expose it:

```yaml
services:
  webui:
    image: ghcr.io/cameronsjo/bosun-webui:latest
    labels:
      - "traefik.enable=true"
      - "traefik.http.routers.bosun-webui.rule=Host(`bosun.example.com`)"
      - "traefik.http.routers.bosun-webui.entrypoints=websecure"
      - "traefik.http.routers.bosun-webui.tls.certresolver=letsencrypt"
```

### With Authelia

For authentication, place Authelia in front of the WebUI:

```yaml
services:
  webui:
    image: ghcr.io/cameronsjo/bosun-webui:latest
    labels:
      - "traefik.http.routers.bosun-webui.middlewares=authelia@docker"
```

## Architecture

```
┌─────────────┐     ┌─────────────┐     ┌─────────────┐
│   Browser   │────▶│   nginx     │────▶│   Bosun     │
│   (React)   │◀────│   WebUI     │◀────│   Daemon    │
└─────────────┘     └─────────────┘     └─────────────┘
                          │
                          ▼
                    /api/* proxy
```

The WebUI is a static React SPA served by nginx. API requests are proxied to the Bosun daemon.

## Development

### Prerequisites

- Node.js 22+
- npm

### Local Development

```bash
cd webui

# Install dependencies
npm install

# Start dev server with hot reload
npm run dev

# Build for production
npm run build
```

The dev server proxies `/api/*` requests to `http://localhost:9090` by default. Set `BOSUN_API_URL` environment variable to change this. Set `BOSUN_BEARER_TOKEN` in the dev server's environment to have the proxy attach the control token, as nginx does in production.

### Building the Docker Image

```bash
cd webui
docker build -t bosun-webui .
```

`sh docker-entrypoint.test.sh` smoke-tests the entrypoint's token checks and rendered nginx config without Docker.

### Browser Tests

```bash
cd webui
node --test 'tests/*.test.*'
```

The tests drive the app in Chromium with a mocked API. Playwright is not a dependency of the WebUI: the tests skip unless `playwright` resolves (for example through `NODE_PATH`). CI does not run them.

## API Endpoints

The WebUI consumes these daemon API endpoints:

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/api/status` | GET | Daemon health and state |
| `/api/containers` | GET | List all containers |
| `/api/containers/{id}/logs` | GET | Get container logs |
| `/api/containers/{id}/restart` | POST | Restart a container (`409` when the daemon runs in dry run mode) |
| `/api/trigger` | POST | Trigger reconciliation |

## Security Considerations

- The WebUI runs as a non-root user inside the container
- The control token (`BOSUN_BEARER_TOKEN`) stays server-side: the entrypoint writes it into the nginx config at start, never into the image or `/config.js`, so the browser never sees it. It may contain only letters, digits and `. _ ~ + / = -`; any other character (including `$`, quotes, spaces and newlines) stops the container with an error
- **Anyone who can reach the WebUI port gets control-API access.** nginx attaches the token to the WebUI's own `/api/` calls, so reaching port 8080 is enough to trigger a reconcile or restart a container. When `BOSUN_BEARER_TOKEN` is set, keep the port off untrusted networks and put an authenticating reverse proxy (Authelia or similar) in front of it
- CSRF guard: nginx adds the token only to requests carrying `X-Bosun-Request: 1`, a custom header the WebUI's client sets on every API call. A cross-site page cannot send that header without a CORS preflight, so a forged form POST reaches the daemon without the token and is rejected with `401`. This does not stop DNS rebinding, where the attacking page is same-origin; restricting reachability or authenticating in front of the WebUI does
- Security headers are set by nginx (X-Frame-Options, X-Content-Type-Options, etc.)
- For production, place the WebUI behind a reverse proxy with TLS
- Consider using Authelia or similar for user authentication

## Troubleshooting

### "Daemon Offline" Banner

This appears when the WebUI cannot reach the Bosun daemon API. Check:

1. Is the daemon running? `docker ps | grep bosun`
2. Is the network correct? The WebUI must be able to reach the daemon
3. Is the API URL configured correctly? Check `BOSUN_API_URL`

### "Authentication Required" Banner (401/403 Errors)

The API refused the request, usually because the daemon requires authentication and the token is missing or invalid:

1. Check if the daemon has bearer auth enabled
2. Verify `BOSUN_BEARER_TOKEN` is set correctly
3. Restart the WebUI container after changing environment variables

### Container Actions Not Working

If restart fails:

1. Check the daemon has access to the Docker socket
2. Verify the container exists and is managed by the daemon
3. Check daemon logs for error details
4. Check whether the daemon runs in dry run mode (`-n` or `DRY_RUN`): it refuses restarts with `409`, and the WebUI shows that message only in the browser console
