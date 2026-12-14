"""Tests for CORS configuration."""

import pytest

pytestmark = pytest.mark.cross_cutting


class TestCors:
    """Verify CORS headers are correctly configured."""

    def test_cors_allows_configured_origin(self, api_client):
        """Response includes Access-Control-Allow-Origin matching the configured origin.

        With CORS_ORIGIN=* in test, the header should be '*'.
        """
        resp = api_client.get(
            "/health",
            headers={"Origin": "http://example.com"},
        )

        assert resp.status_code == 200
        assert "access-control-allow-origin" in resp.headers
        assert resp.headers["access-control-allow-origin"] == "*"

    def test_cors_options_preflight(self, api_client):
        """An OPTIONS preflight request returns proper CORS headers."""
        resp = api_client.session.options(
            f"{api_client.base_url}/api/v1/health",
            headers={
                "Origin": "http://example.com",
                "Access-Control-Request-Method": "GET",
                "Access-Control-Request-Headers": "Authorization, Content-Type",
            },
        )

        # Preflight should succeed with 204 or 200
        assert resp.status_code in (200, 204)
        assert "access-control-allow-origin" in resp.headers
        assert "access-control-allow-methods" in resp.headers
        # Verify allowed methods include those configured
        allowed_methods = resp.headers["access-control-allow-methods"]
        assert "GET" in allowed_methods
        assert "POST" in allowed_methods
        # Regression: PUT was missing, which broke every PUT route from browsers
        assert "PUT" in allowed_methods
        assert "PATCH" in allowed_methods
        assert "DELETE" in allowed_methods

    def test_cors_preflight_allows_put(self, api_client):
        """A preflight for a PUT request (e.g. PUT /users/profile) is allowed."""
        resp = api_client.session.options(
            f"{api_client.base_url}/api/v1/users/profile",
            headers={
                "Origin": "http://example.com",
                "Access-Control-Request-Method": "PUT",
                "Access-Control-Request-Headers": "Authorization, Content-Type",
            },
        )

        assert resp.status_code in (200, 204)
        assert "PUT" in resp.headers["access-control-allow-methods"]

    def test_cors_does_not_include_credentials_header(self, api_client):
        """Response must NOT include Access-Control-Allow-Credentials.

        This API authenticates via a Bearer token, not cookies, so
        `credentials: true` serves no purpose — and combined with a
        wildcard origin (CORS_ORIGIN=*) it was an invalid configuration
        per spec (browsers reject `*` + credentialed requests outright).
        Regression test for that fix: the header must be absent."""
        resp = api_client.get(
            "/health",
            headers={"Origin": "http://example.com"},
        )

        assert resp.status_code == 200
        assert "access-control-allow-credentials" not in resp.headers
