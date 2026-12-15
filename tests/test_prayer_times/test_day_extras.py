"""Today's times carry sunrise, tomorrow's Fajr, Jumu'ah and the time zone (API check row 30).

Calculated times are served from rows put straight into the cache, so these
tests don't depend on the outside calculation service.
"""

from datetime import date, datetime, timedelta
from zoneinfo import ZoneInfo

import pytest

from utils.assertions import assert_success

pytestmark = pytest.mark.prayer_times

TODAY_URL = "/api/v1/prayer-times/today"
LA = "America/Los_Angeles"


def _cache_row(db_connection, user_id, day, fajr, sunrise):
    with db_connection.cursor() as cur:
        cur.execute(
            'INSERT INTO "PrayerTime" (id, "userId", date, fajr, sunrise, zuhr, asr, maghrib, isha, source, "updatedAt") '
            "VALUES (%s, %s, %s, %s, %s, '12:01', '15:02', '17:03', '18:34', 'API', now())",
            (f"pt{user_id}{day.isoformat()}", user_id, day, fajr, sunrise),
        )


def _mark_fetched(db_connection, user_id, when="now()"):
    with db_connection.cursor() as cur:
        cur.execute(
            f'UPDATE "PrayerTimesConfig" SET "lastFetchedAt" = {when} WHERE "userId" = %s',
            (user_id,),
        )


def _jumuah_expected(day_str, zuhr):
    return zuhr if date.fromisoformat(day_str).weekday() == 4 else None


def test_calculated_times_have_sunrise_tomorrow_fajr_and_time_zone(
    api_client, automatic_prayer_config, db_connection
):
    user_id = automatic_prayer_config["user"]["id"]
    today = datetime.now(ZoneInfo(LA)).date()
    _cache_row(db_connection, user_id, today, "05:40", "06:55")
    _cache_row(db_connection, user_id, today + timedelta(days=1), "05:41", "06:56")
    _mark_fetched(db_connection, user_id)

    data = assert_success(
        api_client.get(TODAY_URL, headers=automatic_prayer_config["headers"])
    )["data"]

    assert data["date"] == today.isoformat()
    assert data["fajr"] == "05:40"
    assert data["sunrise"] == "06:55"
    assert data["tomorrowFajr"] == "05:41"
    assert data["timezone"] == LA
    assert data["jumuah"] == _jumuah_expected(data["date"], data["zuhr"])


def test_manual_times_use_manual_fajr_for_tomorrow(api_client, manual_prayer_config):
    data = assert_success(
        api_client.get(TODAY_URL, headers=manual_prayer_config["headers"])
    )["data"]

    assert data["sunrise"] is None
    assert data["tomorrowFajr"] == manual_prayer_config["manualTimes"]["fajr"]
    assert data["jumuah"] == _jumuah_expected(data["date"], data["zuhr"])
    assert "timezone" in data
