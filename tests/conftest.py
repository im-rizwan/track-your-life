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
# TEST_DATABASE_URL  use this running, empty database instead of starting one in Docker.
#                    Its name must end in "_test", so a real one can't be used by mistake.
# TEST_PORT          port for the server under test (default: PORT in .env.test).
# TEST_GO_SERVER     path of the built Go server (see server/README.md). It is tested in
#                    place of the Node.js one, with the tests for what both can do.
# TEST_GO_MIGRATE    path of the Go server's migrate command.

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


def _go_server(env: dict):
    """Start the Go server on an empty database."""
    env = {**env, "MODE": "test"}
    os.environ["JWT_SECRET"] = env["JWT_SECRET"]  # utils/db.py finds a sign-up's code with it
    subprocess.run([os.environ["TEST_GO_MIGRATE"]], env=env, check=True)
    # These tests look codes up under the names that the Node.js server's tables have.
    with psycopg2.connect(env["DATABASE_URL"]) as conn, conn.cursor() as cur:
        with open(os.path.join(PROJECT_ROOT, "server", "tests", "old_names.sql")) as f:
            cur.execute(f.read())
    conn.close()

    log_path = os.path.join(TESTS_DIR, f"go-under-test-{env['PORT']}.log")
    with open(log_path, "w") as log_file:
        proc = subprocess.Popen(
            [os.environ["TEST_GO_SERVER"]], env=env,
            stdout=log_file, stderr=subprocess.STDOUT, start_new_session=True,
        )
        try:
            _wait_for_health(f"http://localhost:{env['PORT']}/health", timeout=30)
        except TimeoutError:
            _stop_app(proc)
            with open(log_path) as f:
                raise RuntimeError(f"The Go server failed to start.\noutput: {f.read()}")
        yield proc
        _stop_app(proc)


@pytest.fixture(scope="session")
def app_process(postgres_container, test_env):
    """Start the Node.js app subprocess, run migrations + seed, then yield."""
    env = {**os.environ, **test_env}

    if os.environ.get("TEST_GO_SERVER"):
        yield from _go_server(env)
        return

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
    log_path = os.path.join(TESTS_DIR, "app-under-test.log")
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


class GoClient(MuhasabahClient):
    """The Go server gives each sign-up a number, and wants it back beside the emailed code.
    These tests were written before that, so the client remembers it for them."""

    numbers = {}

    def post(self, path, json=None, headers=None, **kwargs):
        email = json.get("email") if isinstance(json, dict) else None
        email = email.strip().lower() if isinstance(email, str) else None
        if path.endswith(("/auth/verify-email", "/auth/resend-verification")) and isinstance(json, dict):
            json = {"signUp": self.numbers.get(email, "unknown"), **json}
        resp = super().post(path, json=json, headers=headers, **kwargs)
        if path.endswith("/auth/register") and resp.status_code == 201:
            self.numbers[email] = resp.json()["data"]["signUp"]
        return resp


@pytest.fixture(scope="session")
def api_client(app_process, test_env) -> MuhasabahClient:
    """HTTP client pointed at the running test app."""
    port = test_env.get("PORT", "3001")
    client = GoClient if os.environ.get("TEST_GO_SERVER") else MuhasabahClient
    return client(f"http://localhost:{port}")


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
