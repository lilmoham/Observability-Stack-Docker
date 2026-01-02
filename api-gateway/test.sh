#!/bin/bash

echo "🧪 Testing API Gateway..."
echo ""

BASE_URL="http://localhost:3001"

# Test health endpoint
echo "1️⃣ Testing /health endpoint..."
curl -s "$BASE_URL/health" | jq .
echo ""
echo ""

# Test get user
echo "2️⃣ Testing GET /api/users/123..."
curl -s "$BASE_URL/api/users/123" | jq .
echo ""
echo ""

# Test create order
echo "3️⃣ Testing POST /api/orders..."
curl -s -X POST "$BASE_URL/api/orders" \
  -H "Content-Type: application/json" \
  -d '{"user_id": "456", "items": ["laptop", "mouse"], "total": 1299.99}' | jq .
echo ""
echo ""

# Test metrics endpoint
echo "4️⃣ Testing /metrics endpoint (first 20 lines)..."
curl -s "$BASE_URL/metrics" | head -20
echo ""
echo "..."
echo ""

# Generate some traffic
echo "5️⃣ Generating traffic for metrics..."
for i in {1..10}; do
  curl -s "$BASE_URL/api/users/$i" > /dev/null
done
echo "✅ Generated 10 requests"
echo ""

# Show metrics with our custom metrics
echo "6️⃣ Custom metrics:"
echo ""
echo "Request counts:"
curl -s "$BASE_URL/metrics" | grep "http_requests_total{" | head -5
echo ""
echo "Request durations:"
curl -s "$BASE_URL/metrics" | grep "http_request_duration_seconds_bucket{" | head -5
echo ""
echo "Active connections:"
curl -s "$BASE_URL/metrics" | grep "^active_connections "
echo ""

echo "✅ All tests completed!"
