const express = require('express');
const promClient = require('prom-client');
const { createClient } = require('redis');

const app = express();
const PORT = process.env.PORT || 3002;
const REDIS_URL = process.env.REDIS_URL || 'redis://redis:6379';

app.use(express.json());

// ============================================
// PROMETHEUS METRICS SETUP
// ============================================

const register = new promClient.Registry();
promClient.collectDefaultMetrics({ register });

// RED Metrics (same pattern as api-gateway)
const httpRequestsTotal = new promClient.Counter({
  name: 'http_requests_total',
  help: 'Total number of HTTP requests',
  labelNames: ['method', 'route', 'status_code'],
  registers: [register]
});

const httpRequestDuration = new promClient.Histogram({
  name: 'http_request_duration_seconds',
  help: 'Duration of HTTP requests in seconds',
  labelNames: ['method', 'route', 'status_code'],
  buckets: [0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 2, 5],
  registers: [register]
});

// CACHE METRICS - this is what's new for product-service
// Tracks how effectively our Redis cache is working
const cacheHitsTotal = new promClient.Counter({
  name: 'cache_hits_total',
  help: 'Total number of cache hits',
  labelNames: ['cache_name'],
  registers: [register]
});

const cacheMissesTotal = new promClient.Counter({
  name: 'cache_misses_total',
  help: 'Total number of cache misses',
  labelNames: ['cache_name'],
  registers: [register]
});

// ============================================
// REDIS CLIENT SETUP
// ============================================

const redisClient = createClient({ url: REDIS_URL });

redisClient.on('error', (err) => {
  console.error('Redis connection error:', err.message);
});

redisClient.on('connect', () => {
  console.log('Connected to Redis');
});

// Connect to Redis on startup
(async () => {
  try {
    await redisClient.connect();
  } catch (err) {
    console.error('Failed to connect to Redis:', err.message);
  }
})();

// ============================================
// SIMULATED PRODUCT DATABASE
// Products that would normally live in a real DB
// ============================================

const PRODUCTS = {
  '1': { id: '1', name: 'Laptop Pro 15', price: 1299.99, category: 'electronics', stock: 45 },
  '2': { id: '2', name: 'Wireless Mouse', price: 29.99, category: 'electronics', stock: 200 },
  '3': { id: '3', name: 'USB-C Hub', price: 49.99, category: 'accessories', stock: 150 },
  '4': { id: '4', name: 'Mechanical Keyboard', price: 149.99, category: 'electronics', stock: 75 },
  '5': { id: '5', name: 'Monitor 27"', price: 399.99, category: 'electronics', stock: 30 }
};

const CACHE_TTL = 60; // Cache products for 60 seconds

// ============================================
// METRICS MIDDLEWARE
// ============================================

app.use((req, res, next) => {
  if (req.path === '/metrics' || req.path === '/health') return next();

  const end = httpRequestDuration.startTimer();

  const originalSend = res.send;
  res.send = function (data) {
    const route = req.route ? req.route.path : req.path;
    const labels = {
      method: req.method,
      route: route,
      status_code: res.statusCode
    };
    httpRequestsTotal.inc(labels);
    end(labels);
    originalSend.call(this, data);
  };

  next();
});

// ============================================
// API ENDPOINTS
// ============================================

// Health check
app.get('/health', (req, res) => {
  res.status(200).json({
    status: 'healthy',
    service: 'product-service',
    redis_connected: redisClient.isReady,
    timestamp: new Date().toISOString()
  });
});

// Prometheus metrics endpoint
app.get('/metrics', async (req, res) => {
  res.set('Content-Type', register.contentType);
  res.end(await register.metrics());
});

// GET /api/products - List all products
app.get('/api/products', (req, res) => {
  res.status(200).json({
    products: Object.values(PRODUCTS),
    count: Object.keys(PRODUCTS).length
  });
});

// GET /api/products/:id - Get product by ID (with Redis cache)
// This is where cache_hits_total and cache_misses_total get incremented
app.get('/api/products/:id', async (req, res) => {
  const productId = req.params.id;
  const cacheKey = `product:${productId}`;

  try {
    // Step 1: Check Redis cache first
    if (redisClient.isReady) {
      const cached = await redisClient.get(cacheKey);

      if (cached) {
        // CACHE HIT - product was found in Redis
        cacheHitsTotal.inc({ cache_name: 'products' });
        console.log(`Cache HIT for product ${productId}`);
        return res.status(200).json({
          ...JSON.parse(cached),
          _cache: 'hit'
        });
      }
    }

    // CACHE MISS - product was NOT in Redis
    cacheMissesTotal.inc({ cache_name: 'products' });
    console.log(`Cache MISS for product ${productId}`);

    // Step 2: Look up the product in our "database"
    const product = PRODUCTS[productId];

    if (!product) {
      return res.status(404).json({ error: `Product ${productId} not found` });
    }

    // Step 3: Simulate database query delay (50-150ms)
    await new Promise(resolve => setTimeout(resolve, 50 + Math.random() * 100));

    // Step 4: Store in Redis cache for next time
    if (redisClient.isReady) {
      await redisClient.setEx(cacheKey, CACHE_TTL, JSON.stringify(product));
    }

    return res.status(200).json({
      ...product,
      _cache: 'miss'
    });
  } catch (err) {
    console.error('Error fetching product:', err.message);
    return res.status(500).json({ error: 'Internal server error' });
  }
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
  console.log(`Product Service running on port ${PORT}`);
  console.log(`Metrics available at http://localhost:${PORT}/metrics`);
  console.log(`Health check at http://localhost:${PORT}/health`);
});
