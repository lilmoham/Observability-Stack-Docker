const express = require('express');
const promClient = require('prom-client');

const app = express();
const PORT = process.env.PORT || 3000;

// Middleware to parse JSON
app.use(express.json());

// ============================================
// PROMETHEUS METRICS SETUP
// ============================================

// Create a Registry to register the metrics
const register = new promClient.Registry();

// Add default metrics (CPU, memory, etc.)
promClient.collectDefaultMetrics({ register });

// Custom Metrics - RED Method (Rate, Errors, Duration)

// 1. REQUEST COUNTER - Total HTTP requests
const httpRequestsTotal = new promClient.Counter({
  name: 'http_requests_total',
  help: 'Total number of HTTP requests',
  labelNames: ['method', 'route', 'status_code'],
  registers: [register]
});

// 2. REQUEST DURATION - Histogram for latency
const httpRequestDuration = new promClient.Histogram({
  name: 'http_request_duration_seconds',
  help: 'Duration of HTTP requests in seconds',
  labelNames: ['method', 'route', 'status_code'],
  buckets: [0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 2, 5], // buckets in seconds
  registers: [register]
});

// 3. ACTIVE CONNECTIONS - Gauge for current connections
const activeConnections = new promClient.Gauge({
  name: 'active_connections',
  help: 'Number of active http connections',
  registers: [register]
});

// Middleware to track metrics for all requests
app.use((req, res, next) => {
  // Increment active connections
  activeConnections.inc();

  // Start timer for request duration
  const end = httpRequestDuration.startTimer();

  // Capture the original res.send to hook into response
  const originalSend = res.send;
  
  res.send = function (data) {
    // Record metrics when response is sent
    const route = req.route ? req.route.path : req.path;
    const labels = {
      method: req.method,
      route: route,
      status_code: res.statusCode
    };

    // Record request count
    httpRequestsTotal.inc(labels);

    // Record request duration
    end(labels);

    // Decrement active connections
    activeConnections.dec();

    // Call original send
    originalSend.call(this, data);
  };

  next();
});

// ============================================
// API ENDPOINTS
// ============================================

// Health check endpoint
app.get('/health', (req, res) => {
  res.status(200).json({ 
    status: 'healthy',
    service: 'api-gateway',
    timestamp: new Date().toISOString()
  });
});

// Metrics endpoint for Prometheus scraping
app.get('/metrics', async (req, res) => {
  res.set('Content-Type', register.contentType);
  res.end(await register.metrics());
});

// Get user by ID (simulated endpoint)
app.get('/api/users/:id', (req, res) => {
  const userId = req.params.id;
  
  // Simulate some processing delay
  setTimeout(() => {
    res.status(200).json({
      id: userId,
      name: `User ${userId}`,
      email: `user${userId}@example.com`,
      created_at: new Date().toISOString()
    });
  }, Math.random() * 100); // Random delay 0-100ms
});

// Create order (simulated endpoint)
app.post('/api/orders', (req, res) => {
  const { user_id, items, total } = req.body;

  // Basic validation
  if (!user_id || !items || !total) {
    return res.status(400).json({
      error: 'Missing required fields: user_id, items, total'
    });
  }

  // Simulate processing
  setTimeout(() => {
    const orderId = `ORD-${Date.now()}`;
    
    res.status(201).json({
      order_id: orderId,
      user_id,
      items,
      total,
      status: 'created',
      created_at: new Date().toISOString()
    });
  }, Math.random() * 200); // Random delay 0-200ms
});

// 404 handler
app.use((req, res) => {
  res.status(404).json({ error: 'Not Found' });
});

// Error handler
app.use((err, req, res, next) => {
  console.error('Error:', err);
  res.status(500).json({ error: 'Internal Server Error' });
});

// ============================================
// START SERVER
// ============================================

app.listen(PORT, () => {
  console.log(`🚀 API Gateway running on port ${PORT}`);
  console.log(`📊 Metrics available at http://localhost:${PORT}/metrics`);
  console.log(`💚 Health check at http://localhost:${PORT}/health`);
});
