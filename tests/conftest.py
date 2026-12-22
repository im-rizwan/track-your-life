"""Root conftest.py — session-scoped fixtures for Docker, app process, DB, and API client."""

import os
import time
import subprocess
import signal
import pytest
import requests
import psycopg2

from utils.api_client import MuhasabahClient
from utils.auth_helpers import create_verified_user, get_auth_headers

# ── Optional settings for a run (all unset in CI) ─────────────────────────
#
# TEST_DATABASE_URL  use this running database instead of starting one in Docker.
#                    Its name must end in "_test", so a real one can't be used by mistake.
# TEST_PORT          port for the Node.js server (default: PORT in .env.test).
# TEST_GO_SERVER     path of the built Go server. The tests then talk to it, and it
#                    passes what it doesn't answer itself on to the Node.js server.
# TEST_GO_MIGRATE    path of the Go server's migrate command, run after Prisma's.

# ── Paths ─────────────────────────────────────────────────────────────────

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
PROJECT_ROOT = os.path.dirname(TESTS_DIR)
ENV_TEST_FILE = os.path.join(TESTS_DIR, ".env.test")
DOCKER_COMPOSE_FILE = os.path.join(TESTS_DIR, "docker-compose.test.yml")


def _load_env_test() -> dict:
    """Load .env.test file into a dict."""
    env = {}
    with open(ENV_TEST_FILE) as f:
        for line in f:
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                key, val = line.split("=", 1)
                env[key.strip()] = val.strip()
    if os.environ.get("TEST_DATABASE_URL"):
        env["DATABASE_URL"] = os.environ["TEST_DATABASE_URL"]
        assert env["DATABASE_URL"].endswith("_test"), "not a test database"
    if os.environ.get("TEST_PORT"):
        env["PORT"] = os.environ["TEST_PORT"]
    return env


def _wait_for_health(url: str, timeout: int = 60):
    """Poll a health endpoint until it responds 200 or timeout."""
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            resp = requests.get(url, timeout=3)
            if resp.status_code == 200:
                return
        except requests.ConnectionError:
            pass
        time.sleep(1)
    raise TimeoutError(f"App did not become healthy at {url} within {timeout}s")


def _stop_app(proc):
    """Stop npx and the node process it started."""
    try:
        os.killpg(proc.pid, signal.SIGTERM)
        proc.wait(timeout=10)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait()
    except ProcessLookupError:
        pass


# ── Session-scoped fixtures ───────────────────────────────────────────────


@pytest.fixture(scope="session")
def test_env():
    """Load .env.test variables."""
    return _load_env_test()


@pytest.fixture(scope="session")
def postgres_container():
    """Start PostgreSQL 16 container via docker-compose, tear down after session."""
    if os.environ.get("TEST_DATABASE_URL"):
        yield
        return

    subprocess.run(
        ["docker", "compose", "-f", DOCKER_COMPOSE_FILE, "up", "-d", "--wait"],
        check=True, cwd=TESTS_DIR,
    )
    # Wait for healthy
    deadline = time.time() + 30
    dsn = "postgresql://test_user:test_password@localhost:5433/muhasabah_test"
    while time.time() < deadline:
        try:
            conn = psycopg2.connect(dsn)
            conn.close()
            break
        except psycopg2.OperationalError:
            time.sleep(1)
    else:
        raise TimeoutError("PostgreSQL container did not become ready")

    yield

    subprocess.run(
        ["docker", "compose", "-f", DOCKER_COMPOSE_FILE, "down", "-v"],
        check=True, cwd=TESTS_DIR,
    )


@pytest.fixture(scope="session")
def db_connection(postgres_container, test_env):
    """psycopg2 connection for direct DB access (OTP retrieval)."""
    dsn = test_env["DATABASE_URL"]
    conn = psycopg2.connect(dsn)
    conn.autocommit = True
    yield conn
    conn.close()


@pytest.fixture(scope="session")
def app_process(postgres_container, test_env):
    """Start the Node.js app subprocess, run migrations + seed, then yield."""
    env = {**os.environ, **test_env}

    # Run Prisma migrations
    subprocess.run(
        ["npx", "prisma", "migrate", "deploy"],
        env=env, cwd=PROJECT_ROOT, check=True,
        capture_output=True,
    )

    # Run seed
    subprocess.run(
        ["npx", "prisma", "db", "seed"],
        env=env, cwd=PROJECT_ROOT, check=True,
        capture_output=True,
    )

    # Start the app. Its output goes to a file: a pipe that nobody reads fills
    # up after about 64 KB, and the app then stalls partway through a long run.
    log_path = os.path.join(TESTS_DIR, f"app-under-test-{test_env.get('PORT', '3001')}.log")
    log_file = open(log_path, "w")
    proc = subprocess.Popen(
        ["npx", "tsx", "src/server.ts"],
        env=env, cwd=PROJECT_ROOT,
        stdout=log_file, stderr=subprocess.STDOUT,
        # Own process group, so teardown stops the app itself and not only npx.
        start_new_session=True,
    )

    port = test_env.get("PORT", "3001")
    try:
        _wait_for_health(f"http://localhost:{port}/health", timeout=60)
    except TimeoutError:
        _stop_app(proc)
        log_file.close()
        with open(log_path) as f:
            output = f.read()
        raise RuntimeError(f"App failed to start.\noutput: {output}")

    yield proc

    _stop_app(proc)
    log_file.close()


@pytest.fixture(scope="session")
def go_process(app_process, test_env):
    """Start the Go server in front of the Node.js one, when TEST_GO_SERVER is set."""
    binary = os.environ.get("TEST_GO_SERVER")
    if not binary:
        yield None
        return

    port = int(test_env.get("PORT", "3001")) + 1
    env = {
        **os.environ, **test_env,
        "MODE": "test",
        "PORT": str(port),
        "OLD_SERVER_URL": f"http://localhost:{port - 1}",
        "TRUSTED_PROXIES": "1",
    }
    subprocess.run([os.environ["TEST_GO_MIGRATE"]], env=env, check=True)

    log_path = os.path.join(TESTS_DIR, f"go-under-test-{port}.log")
    with open(log_path, "w") as log_file:
        proc = subprocess.Popen(
            [binary], env=env, stdout=log_file, stderr=subprocess.STDOUT, start_new_session=True,
        )
        try:
            _wait_for_health(f"http://localhost:{port}/health", timeout=30)
        except TimeoutError:
            _stop_app(proc)
            with open(log_path) as f:
                raise RuntimeError(f"The Go server failed to start.\noutput: {f.read()}")
        yield port
        _stop_app(proc)


@pytest.fixture(scope="session")
def api_client(app_process, go_process, test_env) -> MuhasabahClient:
    """HTTP client pointed at the running test app."""
    port = go_process or test_env.get("PORT", "3001")
    return MuhasabahClient(f"http://localhost:{port}")


# ── Reusable auth fixtures (function-scoped, fresh per test) ──────────────


@pytest.fixture
def registered_user(api_client, db_connection):
    """Register + verify a fresh user. Returns dict with email, password, user, tokens."""
    return create_verified_user(api_client, db_connection)


@pytest.fixture
def auth_headers(registered_user):
    """Authorization headers for the registered_user."""
    return get_auth_headers(registered_user["tokens"])


@pytest.fixture
def second_user(api_client, db_connection):
    """A second verified user for cross-user authorization tests."""
    return create_verified_user(api_client, db_connection)


@pytest.fixture
def second_auth_headers(second_user):
    """Authorization headers for the second user."""
    return get_auth_headers(second_user["tokens"])
