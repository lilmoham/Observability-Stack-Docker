import os
import time
import json
import psycopg2
import psycopg2.pool
from flask import Flask, request, jsonify
from prometheus_client import (
    Counter, Histogram, Gauge,
    generate_latest, CONTENT_TYPE_LATEST,
    CollectorRegistry
)

app = Flask(__name__)

# ============================================
# CONFIGURATION
# ============================================

DB_HOST = os.environ.get('DB_HOST', 'postgres')
DB_PORT = os.environ.get('DB_PORT', '5432')
DB_NAME = os.environ.get('DB_NAME', 'userdb')
DB_USER = os.environ.get('DB_USER', 'postgres')
DB_PASSWORD = os.environ.get('DB_PASSWORD', 'postgres')

# ============================================
# PROMETHEUS METRICS SETUP
# ============================================

registry = CollectorRegistry()

# RED Metrics for HTTP (same purpose as api-gateway, just in Python)
http_requests_total = Counter(
    'http_requests_total',
    'Total number of HTTP requests',
    ['method', 'route', 'status_code'],
    registry=registry
)

http_request_duration = Histogram(
    'http_request_duration_seconds',
    'Duration of HTTP requests in seconds',
    ['method', 'route', 'status_code'],
    buckets=[0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 2, 5],
    registry=registry
)

# DATABASE METRICS - this is what's special about user-service
#
# db_connections_active: shows how many connections from our pool
# are currently being used. If this equals max pool size, new
# requests will wait (or fail) until a connection is freed.
#
# db_query_duration_seconds: shows how long each SQL query takes.
# A sudden spike means the database is under load or queries are
# inefficient.

db_connections_active = Gauge(
    'db_connections_active',
    'Number of active database connections in the pool',
    registry=registry
)

db_query_duration = Histogram(
    'db_query_duration_seconds',
    'Duration of database queries in seconds',
    ['query_type', 'table'],
    buckets=[0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5],
    registry=registry
)

# ============================================
# DATABASE CONNECTION POOL
# ============================================

# Connection pool: reuses DB connections instead of opening/closing
# for every request. minconn=2 means 2 connections always ready,
# maxconn=10 means at most 10 simultaneous DB connections.
db_pool = None

def init_db_pool():
    """Initialize the PostgreSQL connection pool."""
    global db_pool
    try:
        db_pool = psycopg2.pool.ThreadedConnectionPool(
            minconn=2,
            maxconn=10,
            host=DB_HOST,
            port=DB_PORT,
            database=DB_NAME,
            user=DB_USER,
            password=DB_PASSWORD
        )
        print(f"Database pool created (min=2, max=10)")
        return True
    except Exception as e:
        print(f"Failed to create database pool: {e}")
        return False

def get_db_connection():
    """Get a connection from the pool and update metrics."""
    if db_pool is None:
        return None
    conn = db_pool.getconn()
    # Update the gauge: how many connections are currently checked out
    db_connections_active.set(_count_active_connections())
    return conn

def release_db_connection(conn):
    """Return a connection to the pool and update metrics."""
    if db_pool is not None and conn is not None:
        db_pool.putconn(conn)
        db_connections_active.set(_count_active_connections())

def _count_active_connections():
    """Count active connections in the pool."""
    if db_pool is None:
        return 0
    # ThreadedConnectionPool tracks used connections internally
    return len(db_pool._used) if hasattr(db_pool, '_used') else 0

def execute_query(query, params=None, query_type='select', table='unknown'):
    """Execute a DB query with timing metrics.
    
    Every query goes through here so we can measure:
    - How long it took (db_query_duration_seconds histogram)
    - Whether it succeeded or failed
    """
    conn = get_db_connection()
    if conn is None:
        return None

    start_time = time.time()
    try:
        cursor = conn.cursor()
        cursor.execute(query, params)

        if query_type in ('insert', 'update', 'delete'):
            conn.commit()
            result = cursor.rowcount
        else:
            result = cursor.fetchall()

        cursor.close()
        return result
    except Exception as e:
        conn.rollback()
        print(f"Query error: {e}")
        return None
    finally:
        # Record how long the query took
        duration = time.time() - start_time
        db_query_duration.labels(query_type=query_type, table=table).observe(duration)
        release_db_connection(conn)

# ============================================
# DATABASE INITIALIZATION
# ============================================

def init_db_tables():
    """Create the users table if it doesn't exist, seed with sample data."""
    conn = get_db_connection()
    if conn is None:
        print("Cannot initialize tables - no database connection")
        return

    try:
        cursor = conn.cursor()

        # Create users table
        cursor.execute('''
            CREATE TABLE IF NOT EXISTS users (
                id SERIAL PRIMARY KEY,
                username VARCHAR(50) UNIQUE NOT NULL,
                email VARCHAR(100) UNIQUE NOT NULL,
                full_name VARCHAR(100) NOT NULL,
                created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
                is_active BOOLEAN DEFAULT TRUE
            )
        ''')

        # Seed sample users if table is empty
        cursor.execute('SELECT COUNT(*) FROM users')
        count = cursor.fetchone()[0]

        if count == 0:
            sample_users = [
                ('alice', 'alice@example.com', 'Alice Johnson'),
                ('bob', 'bob@example.com', 'Bob Smith'),
                ('charlie', 'charlie@example.com', 'Charlie Brown'),
                ('diana', 'diana@example.com', 'Diana Prince'),
                ('eve', 'eve@example.com', 'Eve Wilson')
            ]
            cursor.executemany(
                'INSERT INTO users (username, email, full_name) VALUES (%s, %s, %s)',
                sample_users
            )
            print(f"Seeded {len(sample_users)} sample users")

        conn.commit()
        cursor.close()
    except Exception as e:
        conn.rollback()
        print(f"Error initializing tables: {e}")
    finally:
        release_db_connection(conn)

# ============================================
# REQUEST METRICS MIDDLEWARE
# ============================================

@app.before_request
def before_request():
    """Start timing every incoming request."""
    request._start_time = time.time()

@app.after_request
def after_request(response):
    """Record HTTP metrics after every response is sent."""
    if request.path in ('/metrics', '/health'):
        return response

    duration = time.time() - getattr(request, '_start_time', time.time())
    route = request.url_rule.rule if request.url_rule else request.path

    labels = {
        'method': request.method,
        'route': route,
        'status_code': response.status_code
    }

    http_requests_total.labels(**labels).inc()
    http_request_duration.labels(**labels).observe(duration)

    return response

# ============================================
# API ENDPOINTS
# ============================================

@app.route('/health')
def health():
    db_healthy = db_pool is not None and not db_pool.closed
    return jsonify({
        'status': 'healthy' if db_healthy else 'degraded',
        'service': 'user-service',
        'database_connected': db_healthy,
        'timestamp': time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())
    }), 200 if db_healthy else 503

@app.route('/metrics')
def metrics():
    """Prometheus scrapes this endpoint every 15 seconds."""
    return generate_latest(registry), 200, {'Content-Type': CONTENT_TYPE_LATEST}

@app.route('/api/users', methods=['GET'])
def list_users():
    """List all users from PostgreSQL."""
    rows = execute_query(
        'SELECT id, username, email, full_name, created_at, is_active FROM users ORDER BY id',
        query_type='select', table='users'
    )

    if rows is None:
        return jsonify({'error': 'Database unavailable'}), 503

    users = [{
        'id': row[0],
        'username': row[1],
        'email': row[2],
        'full_name': row[3],
        'created_at': row[4].isoformat() if row[4] else None,
        'is_active': row[5]
    } for row in rows]

    return jsonify({'users': users, 'count': len(users)})

@app.route('/api/users/<int:user_id>', methods=['GET'])
def get_user(user_id):
    """Get a single user by ID from PostgreSQL."""
    rows = execute_query(
        'SELECT id, username, email, full_name, created_at, is_active FROM users WHERE id = %s',
        params=(user_id,),
        query_type='select', table='users'
    )

    if rows is None:
        return jsonify({'error': 'Database unavailable'}), 503

    if len(rows) == 0:
        return jsonify({'error': f'User {user_id} not found'}), 404

    row = rows[0]
    user = {
        'id': row[0],
        'username': row[1],
        'email': row[2],
        'full_name': row[3],
        'created_at': row[4].isoformat() if row[4] else None,
        'is_active': row[5]
    }

    return jsonify(user)

@app.route('/api/users', methods=['POST'])
def create_user():
    """Create a new user in PostgreSQL."""
    data = request.get_json()

    if not data or not all(k in data for k in ('username', 'email', 'full_name')):
        return jsonify({'error': 'Missing required fields: username, email, full_name'}), 400

    result = execute_query(
        'INSERT INTO users (username, email, full_name) VALUES (%s, %s, %s)',
        params=(data['username'], data['email'], data['full_name']),
        query_type='insert', table='users'
    )

    if result is None:
        return jsonify({'error': 'Failed to create user'}), 500

    return jsonify({
        'message': 'User created',
        'username': data['username']
    }), 201

# ============================================
# STARTUP
# ============================================

# Initialize DB on import (when gunicorn loads the app)
if init_db_pool():
    init_db_tables()

if __name__ == '__main__':
    app.run(host='0.0.0.0', port=5000, debug=False)
