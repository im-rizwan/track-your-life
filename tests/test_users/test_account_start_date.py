"""The profile carries the account start date (API check row 36).

Rhythm needs it to mark days before the person joined.
"""

from datetime import datetime, timedelta, timezone

import pytest

from utils.assertions import assert_success

pytestmark = pytest.mark.users


def test_profile_returns_created_at(api_client, auth_headers):
    body = assert_success(api_client.get("/api/v1/users/profile", headers=auth_headers))
    created_at = datetime.fromisoformat(body["data"]["createdAt"].replace("Z", "+00:00"))
    assert abs(datetime.now(timezone.utc) - created_at) < timedelta(hours=1)
