# API Gateway - Observability Stack

Instrumented Node.js/Express service with Prometheus metrics.

## Features

- ✅ RED metrics (Rate, Errors, Duration)
- ✅ Custom Prometheus metrics endpoint
- ✅ Health check endpoint
- ✅ Sample REST API endpoints

## Endpoints

- `GET /health` - Health check
- `GET /metrics` - Prometheus metrics
- `GET /api/users/:id` - Get user by ID
- `POST /api/orders` - Create order

## Metrics Exposed

### Counters
- `http_requests_total{method, route, status_code}` - Total HTTP requests

### Histograms
- `http_request_duration_seconds{method, route, status_code}` - Request latency
  - Buckets: 1ms, 5ms, 10ms, 50ms, 100ms, 500ms, 1s, 2s, 5s

### Gauges
- `active_connections` - Current active connections
- Default Node.js metrics (memory, CPU, etc.)

## Local Development

```bash
# Install dependencies
npm install

# Run locally
npm start

# Test endpoints
curl http://localhost:3000/health
curl http://localhost:3000/metrics
curl http://localhost:3000/api/users/123
curl -X POST http://localhost:3000/api/orders \
  -H "Content-Type: application/json" \
  -d '{"user_id": "123", "items": ["item1", "item2"], "total": 99.99}'
```

## Docker

```bash
# Build image
docker build -t api-gateway .

# Run container
docker run -p 3001:3000 api-gateway
```
