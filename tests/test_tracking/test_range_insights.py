"""Calendars and report totals over a range, for the Rhythm views (flows/15).

Only what was logged is counted: a prayer logged as MISSED never counts,
Jumu'ah fills the Zuhr slot, and a task counts only once it is done.
"""

import uuid
from datetime import date, timedelta

import pytest

from utils.factories import (
    charity_log_payload,
    daily_prayer_payload,
    dhikr_log_payload,
    fasting_log_payload,
    fitness_log_payload,
    fitrah_practice_log_payload,
    intention_log_payload,
    islamic_study_log_payload,
    nutrition_log_payload,
    other_prayer_payload,
    quran_log_payload,
    skill_progress_log_payload,
    task_payload,
)

pytestmark = pytest.mark.tracking

URL = "/api/v1/tracking/summary/insights"
T = "/api/v1/tracking"
# A day's routine counts for someone who hasn't set one up
NO_ROUTINE = {"routinePlanned": 0, "routineKept": 0}


def ago(n):
    return (date.today() - timedelta(days=n)).isoformat()


def status_id(statuses, name):
    return next(s["id"] for s in statuses if s["name"] == name)


def post(api_client, headers, path, body):
    r = api_client.post(f"{T}/{path}", json=body, headers=headers)
    assert r.status_code == 201, r.text
    return r.json()["data"]


def insights(api_client, headers, start, end):
    r = api_client.get(URL, params={"startDate": start, "endDate": end}, headers=headers)
    assert r.status_code == 200, r.text
    return r.json()["data"]


def test_empty_range(api_client, auth_headers):
    data = insights(api_client, auth_headers, ago(30), ago(0))
    assert data["startDate"] == ago(30) and data["endDate"] == ago(0)
    assert data["days"] == []
    assert data["prayers"]["logged"] == 0
    assert [p["days"] for p in data["prayers"]["byPrayer"]] == [0, 0, 0, 0, 0]
    assert data["quran"] == {"verses": 0, "days": 0, "byActivity": [], "bySurah": []}
    assert data["tasks"] == {"done": 0}
    assert data["health"]["sleep"]["typicalMinutes"] is None
    assert data["intentions"] == []


def test_prayers_leave_out_missed_and_count_jumuah_as_zuhr(
    api_client, auth_headers, ref_prayer_statuses, prayer_location_id, other_prayer_type_id
):
    on_time = status_id(ref_prayer_statuses, "PRAYED_ON_TIME")
    late = status_id(ref_prayer_statuses, "PRAYED_LATE")
    missed = status_id(ref_prayer_statuses, "MISSED")
    # Find a Friday in the last week for Jumu'ah
    friday = next(ago(n) for n in range(1, 8) if (date.today() - timedelta(days=n)).weekday() == 4)
    post(api_client, auth_headers, "prayers/daily", daily_prayer_payload(on_time, "FAJR", date=friday, khushuRating=5, prayerLocationId=prayer_location_id))
    post(api_client, auth_headers, "prayers/daily", daily_prayer_payload(late, "JUMMAH", date=friday, khushuRating=3))
    post(api_client, auth_headers, "prayers/daily", daily_prayer_payload(missed, "ASR", date=friday))
    # A day with only a missed prayer has nothing counted
    post(api_client, auth_headers, "prayers/daily", daily_prayer_payload(missed, "ISHA", date=ago(9)))
    post(api_client, auth_headers, "prayers/other", other_prayer_payload(other_prayer_type_id, date=ago(9)))
    post(api_client, auth_headers, "prayers/other", other_prayer_payload(other_prayer_type_id, date=ago(10)))

    data = insights(api_client, auth_headers, ago(12), ago(0))
    days = {d["date"]: d for d in data["days"]}
    assert days[friday]["prayers"] == 2
    assert days[friday]["areas"] == ["prayer"]
    # Other prayers fill the prayer area but not the five
    assert days[ago(9)] == {"date": ago(9), "areas": ["prayer"], "prayers": 0, "quranVerses": 0, "tasksDone": 0, **NO_ROUTINE}
    p = data["prayers"]
    assert p["logged"] == 2
    assert p["days"] == 1
    assert {x["name"]: x["days"] for x in p["byPrayer"]} == {"FAJR": 1, "ZUHR": 1, "ASR": 0, "MAGHRIB": 0, "ISHA": 0}
    assert {x["name"]: x["count"] for x in p["byStatus"]} == {"PRAYED_ON_TIME": 1, "PRAYED_LATE": 1}
    assert [(x["id"], x["count"]) for x in p["byLocation"]] == [(prayer_location_id, 1)]
    assert p["byRating"] == [{"rating": 5, "count": 1}, {"rating": 3, "count": 1}]
    assert len(p["other"]) == 1 and p["other"][0]["count"] == 2 and p["other"][0]["days"] == 2


def _insert_prayer(db_connection, like_id, prayer_name, status, minutes_later, khushu=None):
    """A second row in a slot, as older data can hold (the API now refuses it).

    Copies the user and day of the row like_id, with its own prayer, status and
    rating, changed minutes_later after it and with no location."""
    with db_connection.cursor() as cur:
        cur.execute(
            'INSERT INTO "DailyPrayerLog" (id, "userId", "prayerName", "prayerStatusId", "khushuRating", date, "createdAt", "updatedAt") '
            'SELECT %s, "userId", %s, %s, %s, date, "createdAt", "updatedAt" + make_interval(mins => %s) '
            'FROM "DailyPrayerLog" WHERE id = %s',
            ("cdup" + uuid.uuid4().hex[:20], prayer_name, status, khushu, minutes_later, like_id),
        )
        assert cur.rowcount == 1


def test_old_duplicate_prayers_count_once_per_day_and_slot(
    api_client, auth_headers, db_connection, ref_prayer_statuses, prayer_location_id
):
    on_time = status_id(ref_prayer_statuses, "PRAYED_ON_TIME")
    late = status_id(ref_prayer_statuses, "PRAYED_LATE")
    missed = status_id(ref_prayer_statuses, "MISSED")
    friday = next(ago(n) for n in range(1, 8) if (date.today() - timedelta(days=n)).weekday() == 4)
    day_x, day_y = ago(9), ago(10)

    # A Friday with Jumu'ah and a Zuhr saved later: the Zuhr is the one counted
    jummah = post(api_client, auth_headers, "prayers/daily", daily_prayer_payload(on_time, "JUMMAH", date=friday, khushuRating=5, prayerLocationId=prayer_location_id))
    _insert_prayer(db_connection, jummah["id"], "ZUHR", late, 5, khushu=2)
    # Two Fajr rows where the later one is "Not prayed": the earlier one is counted
    fajr_x = post(api_client, auth_headers, "prayers/daily", daily_prayer_payload(on_time, "FAJR", date=day_x))
    _insert_prayer(db_connection, fajr_x["id"], "FAJR", missed, 5)
    # Two Fajr rows both prayed: the later one is counted
    fajr_y = post(api_client, auth_headers, "prayers/daily", daily_prayer_payload(late, "FAJR", date=day_y, khushuRating=4))
    _insert_prayer(db_connection, fajr_y["id"], "FAJR", on_time, 5, khushu=3)

    data = insights(api_client, auth_headers, ago(12), ago(0))
    days = {d["date"]: d for d in data["days"]}
    assert (days[friday]["prayers"], days[day_x]["prayers"], days[day_y]["prayers"]) == (1, 1, 1)
    p = data["prayers"]
    assert p["logged"] == 3
    assert p["logged"] == sum(x["days"] for x in p["byPrayer"])
    assert p["logged"] == sum(x["count"] for x in p["byStatus"])
    assert {x["name"]: x["days"] for x in p["byPrayer"]} == {"FAJR": 2, "ZUHR": 1, "ASR": 0, "MAGHRIB": 0, "ISHA": 0}
    assert {x["name"]: x["count"] for x in p["byStatus"]} == {"PRAYED_ON_TIME": 2, "PRAYED_LATE": 1}
    # The Jumu'ah row (with the location and a 5) gave way to the later Zuhr
    assert p["byLocation"] == []
    assert p["byRating"] == [{"rating": 3, "count": 1}, {"rating": 2, "count": 1}]


def test_areas_and_totals(
    api_client,
    auth_headers,
    quran_activity_type_id,
    dhikr_type_id,
    fasting_type_id,
    charity_type_id,
    islamic_study_subject_id,
    study_mode_id,
    fitness_activity_id,
    nutrition_food_id,
    fitrah_practice_ids,
):
    d = ago(2)
    post(api_client, auth_headers, "quran", quran_log_payload(quran_activity_type_id, date=d, surahName="Al-Kahf", surahNumber=18, versesCount=20))
    post(api_client, auth_headers, "quran", quran_log_payload(quran_activity_type_id, date=ago(3), surahName="Al-Mulk", surahNumber=67, versesCount=30))
    post(api_client, auth_headers, "dhikr", dhikr_log_payload(dhikr_type_id, date=d, count=100))
    post(api_client, auth_headers, "dhikr", dhikr_log_payload(dhikr_type_id, date=d, count=33))
    post(api_client, auth_headers, "fasting", fasting_log_payload(fasting_type_id, date=d))
    post(api_client, auth_headers, "charity", charity_log_payload(charity_type_id, date=d))
    post(api_client, auth_headers, "islamic-study", islamic_study_log_payload(islamic_study_subject_id, study_mode_id, date=d, durationMins=90))
    post(api_client, auth_headers, "fitness", fitness_log_payload(fitness_activity_id, date=d, quantity=40, quantityUnit="minutes"))
    # Reps aren't time moved, but the day still has health logged
    post(api_client, auth_headers, "fitness", fitness_log_payload(fitness_activity_id, date=ago(4), quantity=20, quantityUnit="reps"))
    post(api_client, auth_headers, "nutrition", nutrition_log_payload(nutrition_food_id, date=d))
    post(api_client, auth_headers, "fitrah-practices", fitrah_practice_log_payload(fitrah_practice_ids, date=d))

    data = insights(api_client, auth_headers, ago(6), ago(0))
    days = {x["date"]: x for x in data["days"]}
    assert days[d]["areas"] == ["quran", "dhikr", "fasting", "charity", "study", "health"]
    assert days[d]["quranVerses"] == 20
    assert days[ago(4)]["areas"] == ["health"]
    assert [x["date"] for x in data["days"]] == sorted(days)

    q = data["quran"]
    assert q["verses"] == 50 and q["days"] == 2
    assert [s["surahName"] for s in q["bySurah"]] == ["Al-Mulk", "Al-Kahf"]
    assert q["byActivity"][0]["verses"] == 50
    assert data["dhikr"]["count"] == 133 and data["dhikr"]["days"] == 1
    assert data["dhikr"]["byType"][0]["count"] == 133
    assert data["fasting"]["count"] == 1 and data["charity"]["count"] == 1
    assert data["study"] == {
        "minutes": 90,
        "sessions": 1,
        "days": 1,
        "bySubject": [{"id": islamic_study_subject_id, "name": data["study"]["bySubject"][0]["name"], "minutes": 90}],
    }
    h = data["health"]
    assert h["days"] == 2
    assert h["movement"]["minutes"] == 40 and h["movement"]["days"] == 1
    assert len(h["foods"]) == 1 and h["foods"][0]["days"] == 1
    assert sorted(x["id"] for x in h["fitrah"]) == sorted(fitrah_practice_ids)


def test_tasks_count_only_when_done(api_client, auth_headers, ref_task_statuses, intention_id):
    done = status_id(ref_task_statuses, "COMPLETED")
    doing = status_id(ref_task_statuses, "IN_PROGRESS")
    post(api_client, auth_headers, "tasks", task_payload(date=ago(1), taskStatusId=done, intentionId=intention_id))
    post(api_client, auth_headers, "tasks", task_payload(date=ago(1), taskStatusId=done))
    post(api_client, auth_headers, "tasks", task_payload(date=ago(2), taskStatusId=doing, intentionId=intention_id))
    post(api_client, auth_headers, "tasks", task_payload(date=ago(3)))
    post(api_client, auth_headers, "intentions", intention_log_payload(intention_id, date=ago(5), startDate=ago(5), endDate=ago(1)))

    data = insights(api_client, auth_headers, ago(7), ago(0))
    assert data["tasks"] == {"done": 2}
    assert data["days"] == [{"date": ago(1), "areas": ["tasks"], "prayers": 0, "quranVerses": 0, "tasksDone": 2, **NO_ROUTINE}]
    assert len(data["intentions"]) == 1
    hold = data["intentions"][0]
    assert hold["intentionId"] == intention_id
    assert (hold["startDate"], hold["endDate"], hold["tasksDone"]) == (ago(5), ago(1), 1)

    # A hold that ended before the range is left out
    later = insights(api_client, auth_headers, ago(0), ago(0))
    assert later["intentions"] == []


def test_each_hold_counts_tasks_done_in_its_own_dates(api_client, auth_headers, ref_task_statuses, intention_id):
    done = status_id(ref_task_statuses, "COMPLETED")
    post(api_client, auth_headers, "intentions", intention_log_payload(intention_id, date=ago(10), startDate=ago(10), endDate=ago(7)))
    post(api_client, auth_headers, "intentions", intention_log_payload(intention_id, date=ago(4), startDate=ago(4), endDate=ago(1)))
    for day in (ago(8), ago(8), ago(2), ago(5)):
        post(api_client, auth_headers, "tasks", task_payload(date=day, taskStatusId=done, intentionId=intention_id))

    data = insights(api_client, auth_headers, ago(12), ago(0))
    assert data["tasks"] == {"done": 4}
    # The task on day 5 falls between the two holds, so neither counts it
    assert [(h["startDate"], h["tasksDone"]) for h in data["intentions"]] == [(ago(10), 2), (ago(4), 1)]

    # A hold is counted only within the range too
    clipped = insights(api_client, auth_headers, ago(7), ago(0))
    assert [(h["startDate"], h["tasksDone"]) for h in clipped["intentions"]] == [(ago(10), 0), (ago(4), 1)]


def test_skills_moved(api_client, auth_headers, skill_id):
    post(api_client, auth_headers, "skills", skill_progress_log_payload(skill_id, date=ago(20), progress=25))
    post(api_client, auth_headers, "skills", skill_progress_log_payload(skill_id, date=ago(3), progress=40))
    post(api_client, auth_headers, "skills", skill_progress_log_payload(skill_id, date=ago(1), progress=50))
    data = insights(api_client, auth_headers, ago(7), ago(0))
    skill = next(s for s in data["skills"] if s["id"] == skill_id)
    assert (skill["progressBefore"], skill["firstProgress"], skill["lastProgress"], skill["entries"]) == (25, 40, 50, 2)
    assert skill["topicsTotal"] == 0
    # A range with no entries still lists the skill, unchanged
    quiet = insights(api_client, auth_headers, ago(15), ago(10))
    skill = next(s for s in quiet["skills"] if s["id"] == skill_id)
    assert (skill["progressBefore"], skill["firstProgress"], skill["entries"]) == (25, None, 0)
    assert skill["archived"] is False


def test_skills_listed_only_once_they_existed(api_client, auth_headers):
    # Made today with no entries: not part of a range that ended before today
    made = api_client.post("/api/v1/customization/skills", json={"name": "Made today"}, headers=auth_headers)
    assert made.status_code == 201, made.text
    skill_id = made.json()["data"]["id"]
    assert all(s["id"] != skill_id for s in insights(api_client, auth_headers, ago(40), ago(10))["skills"])
    assert any(s["id"] == skill_id for s in insights(api_client, auth_headers, ago(10), ago(0))["skills"])


def test_archived_skills_listed_only_for_entries_in_range(api_client, auth_headers, skill_id):
    post(api_client, auth_headers, "skills", skill_progress_log_payload(skill_id, date=ago(3), progress=30))
    r = api_client.post(f"/api/v1/customization/skills/{skill_id}/archive", headers=auth_headers)
    assert r.status_code == 200, r.text
    skill = next(s for s in insights(api_client, auth_headers, ago(7), ago(0))["skills"] if s["id"] == skill_id)
    assert skill["archived"] is True and skill["entries"] == 1
    assert all(s["id"] != skill_id for s in insights(api_client, auth_headers, ago(2), ago(0))["skills"])


def test_other_peoples_logs_are_never_counted(api_client, auth_headers, second_auth_headers, dhikr_type_id):
    post(api_client, auth_headers, "dhikr", dhikr_log_payload(dhikr_type_id, date=ago(1)))
    data = insights(api_client, second_auth_headers, ago(7), ago(0))
    assert data["days"] == [] and data["dhikr"]["count"] == 0


@pytest.mark.parametrize(
    "start,end",
    [("2026-02-10", "2026-02-01"), ("2025-01-01", "2026-01-02"), ("2026-13-01", "2026-12-31"), (None, "2026-12-31")],
)
def test_bad_ranges(api_client, auth_headers, start, end):
    params = {"endDate": end} if start is None else {"startDate": start, "endDate": end}
    resp = api_client.get(URL, params=params, headers=auth_headers)
    assert resp.status_code == 422, resp.text
    body = resp.json()
    assert body["success"] is False and body["error"]["code"] == "VALIDATION_ERROR"


def test_leap_year_allowed(api_client, auth_headers):
    resp = api_client.get(URL, params={"startDate": "2024-01-01", "endDate": "2024-12-31"}, headers=auth_headers)
    assert resp.status_code == 200, resp.text


def test_needs_sign_in(api_client):
    resp = api_client.get(URL, params={"startDate": ago(1), "endDate": ago(0)})
    assert resp.status_code == 401
