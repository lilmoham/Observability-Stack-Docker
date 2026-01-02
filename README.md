# Observability Stack for Microservices

A production-ready observability platform demonstrating distributed monitoring, logging, and tracing for microservices architecture.

## Stack

- **Prometheus** - Metrics collection and time-series database
- **Grafana** - Visualization and dashboarding
- **Loki** - Log aggregation (coming soon)
- **Tempo** - Distributed tracing (coming soon)

## Quick Start

```bash
# Start the observability stack
cd Docker
docker compose up -d

# Access services
# Grafana: http://localhost:3000 (admin/admin)
# Prometheus: http://localhost:9090
```

## Project Status

- ✅ Step 1: Foundation Setup (Prometheus + Grafana)
- 🚧 Step 2: API Gateway microservice with instrumentation
- ⏳ Step 3: Additional microservices
- ⏳ Step 4: Loki log aggregation
- ⏳ Step 5: Tempo distributed tracing

## Architecture

This project demonstrates a complete observability solution including:
- Custom application metrics (RED method)
- Alerting rules and dashboards
- Distributed tracing across services
- Log-metrics-traces correlation

## License

MIT
