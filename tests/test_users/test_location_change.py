"""A location change refreshes prayer times (API check row 22).

Settings promises that times follow a new city from today, so new
coordinates drop the cached times, and a city change without coordinates
drops the old city's coordinates instead of keeping them.
"""

import pytest

from utils.assertions import assert_success

pytestmark = pytest.mark.users

PROFILE = "/api/v1/users/profile"


def _cached_rows(db_connection, user_id):
    with db_connection.cursor() as cur:
        cur.execute('SELECT count(*) FROM "PrayerTime" WHERE "userId" = %s', (user_id,))
        return cur.fetchone()[0]


def _seed_cache(db_connection, user_id):
    with db_connection.cursor() as cur:
        cur.execute(
            'INSERT INTO "PrayerTime" (id, "userId", date, fajr, zuhr, asr, maghrib, isha, source, "updatedAt") '
            "VALUES (%s, %s, CURRENT_DATE, '05:00', '12:00', '15:00', '18:00', '19:30', 'API', now())",
            (f"cache{user_id}", user_id),
        )


def _set_location(api_client, headers, **fields):
    return assert_success(api_client.put(PROFILE, json=fields, headers=headers))["data"]


def test_new_coordinates_drop_cached_times(api_client, auth_headers, registered_user, db_connection):
    user_id = registered_user["user"]["id"]
    _set_location(api_client, auth_headers, city="London", country="United Kingdom",
                  latitude=51.5074, longitude=-0.1278)
    _seed_cache(db_connection, user_id)
    assert _cached_rows(db_connection, user_id) == 1

    data = _set_location(api_client, auth_headers, city="Manchester", country="United Kingdom",
                         latitude=53.4808, longitude=-2.2426)
    assert data["latitude"] == 53.4808
    assert _cached_rows(db_connection, user_id) == 0


def test_same_coordinates_keep_cached_times(api_client, auth_headers, registered_user, db_connection):
    user_id = registered_user["user"]["id"]
    _set_location(api_client, auth_headers, latitude=51.5074, longitude=-0.1278)
    _seed_cache(db_connection, user_id)

    _set_location(api_client, auth_headers, displayName="Same Place", latitude=51.5074, longitude=-0.1278)
    assert _cached_rows(db_connection, user_id) == 1


def test_city_change_without_coordinates_clears_old_coordinates(
    api_client, auth_headers, registered_user, db_connection
):
    user_id = registered_user["user"]["id"]
    _set_location(api_client, auth_headers, city="London", country="United Kingdom",
                  latitude=51.5074, longitude=-0.1278)
    _seed_cache(db_connection, user_id)

    data = _set_location(api_client, auth_headers, city="Karachi", country="Pakistan")
    assert data["city"] == "Karachi"
    assert data["latitude"] is None
    assert data["longitude"] is None
    assert data["timezone"] is None
    assert _cached_rows(db_connection, user_id) == 0


def test_name_change_keeps_location(api_client, auth_headers):
    _set_location(api_client, auth_headers, city="London", country="United Kingdom",
                  latitude=51.5074, longitude=-0.1278)
    data = _set_location(api_client, auth_headers, displayName="New Name", city="London")
    assert data["latitude"] == 51.5074
    assert data["timezone"] == "Europe/London"
