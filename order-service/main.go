package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// ============================================
// CONFIGURATION
// ============================================

var (
	port              = getEnv("PORT", "8080")
	userServiceURL    = getEnv("USER_SERVICE_URL", "http://user-service:5000")
	productServiceURL = getEnv("PRODUCT_SERVICE_URL", "http://product-service:3002")
)

// ============================================
// PROMETHEUS METRICS
// ============================================

// RED Metrics for INCOMING requests (same purpose as other services)
var httpRequestsTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "http_requests_total",
		Help: "Total number of incoming HTTP requests",
	},
	[]string{"method", "route", "status_code"},
)

var httpRequestDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "Duration of incoming HTTP requests in seconds",
		Buckets: []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 2, 5},
	},
	[]string{"method", "route", "status_code"},
)

// HTTP CLIENT METRICS for OUTBOUND requests - this is what's special
// about order-service. These track calls TO other services.
//
// Example: if order-service calls user-service and it takes 2 seconds,
// http_client_request_duration_seconds{target_service="user-service"} = 2.0
//
// This lets you answer: "Is order-service slow because user-service is slow?"
var httpClientRequestsTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "http_client_requests_total",
		Help: "Total number of outbound HTTP requests to other services",
	},
	[]string{"target_service", "method", "status_code"},
)

var httpClientRequestDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "http_client_request_duration_seconds",
		Help:    "Duration of outbound HTTP requests to other services in seconds",
		Buckets: []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
	},
	[]string{"target_service", "method", "status_code"},
)

func init() {
	prometheus.MustRegister(httpRequestsTotal)
	prometheus.MustRegister(httpRequestDuration)
	prometheus.MustRegister(httpClientRequestsTotal)
	prometheus.MustRegister(httpClientRequestDuration)
}

// ============================================
// INSTRUMENTED HTTP CLIENT
// ============================================

// instrumentedHTTPCall wraps every outbound HTTP request with metrics.
// Instead of calling http.Get() directly, we call this function so
// that every call to user-service or product-service is measured.
func instrumentedHTTPCall(targetService, method, url string) (*http.Response, []byte, error) {
	start := time.Now()

	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create request: %w", err)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)

	duration := time.Since(start).Seconds()

	if err != nil {
		// Record failed request (no status code available)
		httpClientRequestsTotal.WithLabelValues(targetService, method, "error").Inc()
		httpClientRequestDuration.WithLabelValues(targetService, method, "error").Observe(duration)
		return nil, nil, fmt.Errorf("request to %s failed: %w", targetService, err)
	}

	statusCode := strconv.Itoa(resp.StatusCode)

	// Record successful request with actual status code
	httpClientRequestsTotal.WithLabelValues(targetService, method, statusCode).Inc()
	httpClientRequestDuration.WithLabelValues(targetService, method, statusCode).Observe(duration)

	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return resp, nil, fmt.Errorf("failed to read response body: %w", err)
	}

	return resp, body, nil
}

// ============================================
// DATA TYPES
// ============================================

type Order struct {
	ID        string    `json:"order_id"`
	UserID    int       `json:"user_id"`
	ProductID int       `json:"product_id"`
	Quantity  int       `json:"quantity"`
	Status    string    `json:"status"`
	User      any       `json:"user,omitempty"`
	Product   any       `json:"product,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type OrderRequest struct {
	UserID    int `json:"user_id"`
	ProductID int `json:"product_id"`
	Quantity  int `json:"quantity"`
}

// In-memory order storage (simulating a database)
var (
	orders   = make(map[string]Order)
	ordersMu sync.RWMutex
	orderSeq int
)

// ============================================
// METRICS MIDDLEWARE
// ============================================

// metricsMiddleware wraps an HTTP handler to record request metrics.
// Same concept as the Express middleware in api-gateway, just in Go.
func metricsMiddleware(route string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Wrap ResponseWriter to capture status code
		wrapped := &statusRecorder{ResponseWriter: w, statusCode: 200}
		handler(wrapped, r)

		duration := time.Since(start).Seconds()
		statusCode := strconv.Itoa(wrapped.statusCode)

		httpRequestsTotal.WithLabelValues(r.Method, route, statusCode).Inc()
		httpRequestDuration.WithLabelValues(r.Method, route, statusCode).Observe(duration)
	}
}

type statusRecorder struct {
	http.ResponseWriter
	statusCode int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.statusCode = code
	r.ResponseWriter.WriteHeader(code)
}

// ============================================
// HANDLERS
// ============================================

func healthHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"status":    "healthy",
		"service":   "order-service",
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
}

func listOrdersHandler(w http.ResponseWriter, r *http.Request) {
	ordersMu.RLock()
	defer ordersMu.RUnlock()

	orderList := make([]Order, 0, len(orders))
	for _, o := range orders {
		orderList = append(orderList, o)
	}

	writeJSON(w, 200, map[string]any{
		"orders": orderList,
		"count":  len(orderList),
	})
}

func createOrderHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "Method not allowed"})
		return
	}

	var req OrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "Invalid JSON body"})
		return
	}

	if req.UserID == 0 || req.ProductID == 0 || req.Quantity == 0 {
		writeJSON(w, 400, map[string]string{"error": "user_id, product_id, and quantity are required"})
		return
	}

	// ---- INTER-SERVICE COMMUNICATION ----
	// This is where the HTTP client instrumentation matters!
	// We call both services and measure how long each takes.

	// 1. Validate user exists by calling user-service
	userURL := fmt.Sprintf("%s/api/users/%d", userServiceURL, req.UserID)
	userResp, userBody, err := instrumentedHTTPCall("user-service", "GET", userURL)
	if err != nil {
		log.Printf("Failed to reach user-service: %v", err)
		writeJSON(w, 503, map[string]string{"error": "user-service unavailable"})
		return
	}
	if userResp.StatusCode != 200 {
		writeJSON(w, 400, map[string]string{"error": fmt.Sprintf("User %d not found", req.UserID)})
		return
	}

	// 2. Validate product exists by calling product-service
	productURL := fmt.Sprintf("%s/api/products/%d", productServiceURL, req.ProductID)
	productResp, productBody, err := instrumentedHTTPCall("product-service", "GET", productURL)
	if err != nil {
		log.Printf("Failed to reach product-service: %v", err)
		writeJSON(w, 503, map[string]string{"error": "product-service unavailable"})
		return
	}
	if productResp.StatusCode != 200 {
		writeJSON(w, 400, map[string]string{"error": fmt.Sprintf("Product %d not found", req.ProductID)})
		return
	}

	// Parse responses to include in order
	var userData, productData any
	json.Unmarshal(userBody, &userData)
	json.Unmarshal(productBody, &productData)

	// 3. Create the order
	ordersMu.Lock()
	orderSeq++
	orderID := fmt.Sprintf("ORD-%d-%d", time.Now().Unix(), orderSeq)
	order := Order{
		ID:        orderID,
		UserID:    req.UserID,
		ProductID: req.ProductID,
		Quantity:  req.Quantity,
		Status:    "created",
		User:      userData,
		Product:   productData,
		CreatedAt: time.Now().UTC(),
	}
	orders[orderID] = order
	ordersMu.Unlock()

	log.Printf("Order created: %s (user=%d, product=%d, qty=%d)", orderID, req.UserID, req.ProductID, req.Quantity)
	writeJSON(w, 201, order)
}

func getOrderHandler(w http.ResponseWriter, r *http.Request) {
	// Extract order ID from path: /api/orders/{id}
	orderID := r.URL.Path[len("/api/orders/"):]
	if orderID == "" {
		writeJSON(w, 400, map[string]string{"error": "Order ID required"})
		return
	}

	ordersMu.RLock()
	order, exists := orders[orderID]
	ordersMu.RUnlock()

	if !exists {
		writeJSON(w, 404, map[string]string{"error": fmt.Sprintf("Order %s not found", orderID)})
		return
	}

	writeJSON(w, 200, order)
}

// ============================================
// HELPERS
// ============================================

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func getEnv(key, fallback string) string {
	if val, exists := os.LookupEnv(key); exists {
		return val
	}
	return fallback
}

// ============================================
// MAIN
// ============================================

func main() {
	rand.New(rand.NewSource(time.Now().UnixNano()))

	mux := http.NewServeMux()

	// Routes
	mux.HandleFunc("/health", healthHandler)
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/api/orders", metricsMiddleware("/api/orders", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			listOrdersHandler(w, r)
		case http.MethodPost:
			createOrderHandler(w, r)
		default:
			writeJSON(w, 405, map[string]string{"error": "Method not allowed"})
		}
	}))
	mux.HandleFunc("/api/orders/", metricsMiddleware("/api/orders/:id", getOrderHandler))

	log.Printf("Order Service running on port %s", port)
	log.Printf("Metrics available at http://localhost:%s/metrics", port)
	log.Printf("Health check at http://localhost:%s/health", port)
	log.Printf("User Service URL: %s", userServiceURL)
	log.Printf("Product Service URL: %s", productServiceURL)

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	if err := server.ListenAndServe(); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
