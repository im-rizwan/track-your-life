"""Logs on built-ins the sync has set inactive.

The built-in sync (src/core/database/built-ins.ts) sets built-ins that are no
longer on a list inactive instead of deleting them, so the logs that use them
keep them. The app sends a log's own item again on every edit, so such a log
must still be editable while it keeps that item. A new log can't use an
inactive built-in, and neither can another log be switched to one.
"""

import uuid

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.factories import (
    charity_log_payload,
    daily_prayer_payload,
    dhikr_log_payload,
    fasting_log_payload,
    fitness_log_payload,
    fitrah_practice_log_payload,
    islamic_study_log_payload,
    nutrition_log_payload,
    other_prayer_payload,
)

pytestmark = pytest.mark.tracking

CUSTOM = "/api/v1/customization"
TRACK = "/api/v1/tracking"
PRAYERS = ["FAJR", "ASR", "MAGHRIB"]


class Kind:
    def __init__(self, slug, table, log_path, field, rel, payload, edit_extra=None):
        self.slug = slug
        self.table = table
        self.log_path = log_path
        self.field = field
        self.rel = rel
        self.payload = payload  # (item id, n, ctx) -> log payload
        self.edit_extra = edit_extra or {}

    def body(self, item_id):
        value = [item_id] if self.field == "practices" else item_id
        return {self.field: value, **self.edit_extra}

    def shown(self, log):
        if self.field == "practices":
            return [p["practice"]["name"] for p in log["practices"]]
        return log[self.rel]["name"]


KINDS = [
    Kind("prayer-locations", "PrayerLocation", "prayers/daily", "prayerLocationId", "prayerLocation",
         lambda i, n, c: daily_prayer_payload(c["prayer_status_id"], PRAYERS[n], prayerLocationId=i)),
    Kind("other-prayer-types", "OtherPrayerType", "prayers/other", "otherPrayerTypeId", "otherPrayerType",
         lambda i, n, c: other_prayer_payload(i), {"rakahs": 4}),
    Kind("dhikr-types", "DhikrType", "dhikr", "dhikrTypeId", "dhikrType",
         lambda i, n, c: dhikr_log_payload(i), {"count": 99}),
    Kind("fasting-types", "FastingType", "fasting", "fastingTypeId", "fastingType",
         lambda i, n, c: fasting_log_payload(i), {"notes": "edited"}),
    Kind("charity-types", "CharityType", "charity", "charityTypeId", "charityType",
         lambda i, n, c: charity_log_payload(i), {"notes": "edited"}),
    Kind("islamic-study-subjects", "IslamicStudySubject", "islamic-study", "subjectId", "subject",
         lambda i, n, c: islamic_study_log_payload(i, c["study_mode_id"]), {"notes": "edited"}),
    Kind("study-modes", "StudyMode", "islamic-study", "studyModeId", "studyMode",
         lambda i, n, c: islamic_study_log_payload(c["islamic_study_subject_id"], i), {"notes": "edited"}),
    Kind("fitness-activities", "FitnessActivity", "fitness", "fitnessActivityId", "fitnessActivity",
         lambda i, n, c: fitness_log_payload(i), {"quantity": 45}),
    Kind("nutrition-foods", "NutritionFood", "nutrition", "nutritionFoodId", "nutritionFood",
         lambda i, n, c: nutrition_log_payload(i), {"notes": "edited"}),
    Kind("fitrah-practices", "FitrahPractice", "fitrah-practices", "practices", None,
         lambda i, n, c: fitrah_practice_log_payload([i]), {"notes": "edited"}),
]


def new_id() -> str:
    """A cuid-shaped id, as the API's validation expects."""
    return "c" + uuid.uuid4().hex


def execute(conn, sql, params=()):
    with conn.cursor() as cur:
        cur.execute(sql, params)


def add_built_in(conn, table, name):
    row_id = new_id()
    extra_cols, extra_vals = ("", ())
    if table == "OtherPrayerType":
        extra_cols, extra_vals = (', "requiresRakahCount"', (False,))
    execute(conn, f'INSERT INTO "{table}" (id, "userId", name, "isDefault", "isActive", "updatedAt"'
                  f'{extra_cols}) VALUES (%s, NULL, %s, true, true, now()'
                  f'{", %s" * len(extra_vals)})', (row_id, name, *extra_vals))
    return row_id


def set_active(conn, table, row_id, active):
    execute(conn, f'UPDATE "{table}" SET "isActive" = %s WHERE id = %s', (active, row_id))


def remove_built_ins(conn, kind, ids):
    """Delete the logs on these rows, then the rows, so the shared database
    is left as the other tests expect it."""
    log_tables = {
        "PrayerLocation": ("DailyPrayerLog", "prayerLocationId"),
        "OtherPrayerType": ("OtherPrayerLog", "otherPrayerTypeId"),
        "DhikrType": ("DhikrLog", "dhikrTypeId"),
        "FastingType": ("FastingLog", "fastingTypeId"),
        "CharityType": ("CharityLog", "charityTypeId"),
        "IslamicStudySubject": ("IslamicStudyLog", "subjectId"),
        "StudyMode": ("IslamicStudyLog", "studyModeId"),
        "FitnessActivity": ("FitnessLog", "fitnessActivityId"),
        "NutritionFood": ("NutritionLog", "nutritionFoodId"),
    }
    for row_id in ids:
        if kind.table == "FitrahPractice":
            execute(conn, 'DELETE FROM "FitrahPracticeLog" WHERE id IN (SELECT "logId" FROM '
                          '"FitrahPracticeOnLog" WHERE "practiceId" = %s)', (row_id,))
        else:
            log_table, fk = log_tables[kind.table]
            execute(conn, f'DELETE FROM "{log_table}" WHERE "{fk}" = %s', (row_id,))
        execute(conn, f'DELETE FROM "{kind.table}" WHERE id = %s', (row_id,))


@pytest.fixture
def ctx(prayer_status_id, islamic_study_subject_id, study_mode_id):
    return {
        "prayer_status_id": prayer_status_id,
        "islamic_study_subject_id": islamic_study_subject_id,
        "study_mode_id": study_mode_id,
    }


@pytest.mark.parametrize("kind", KINDS, ids=lambda k: k.slug)
def test_log_on_inactive_built_in_stays_editable(api_client, auth_headers, db_connection, ctx, kind):
    tag = uuid.uuid4().hex[:6]
    retired_id = add_built_in(db_connection, kind.table, f"Retired {tag}")
    other_retired_id = add_built_in(db_connection, kind.table, f"Also Retired {tag}")
    log_url = f"{TRACK}/{kind.log_path}"
    try:
        # Logged while the built-in was still on the list, as in production.
        old_log = assert_created(
            api_client.post(log_url, json=kind.payload(retired_id, 0, ctx), headers=auth_headers)
        )["data"]
        set_active(db_connection, kind.table, retired_id, False)
        set_active(db_connection, kind.table, other_retired_id, False)

        # Editing the log, resending its own (now inactive) item, still saves.
        resp = api_client.put(f"{log_url}/{old_log['id']}", json=kind.body(retired_id),
                              headers=auth_headers)
        edited = assert_success(resp)["data"]
        expected = [f"Retired {tag}"] if kind.field == "practices" else f"Retired {tag}"
        assert kind.shown(edited) == expected
        for key, value in kind.edit_extra.items():
            assert edited[key] == value, key

        # A new log can't use an inactive built-in.
        resp = api_client.post(log_url, json=kind.payload(retired_id, 1, ctx), headers=auth_headers)
        assert_error(resp, 400)

        # Nor can a log be switched to another inactive built-in.
        resp = api_client.put(f"{log_url}/{old_log['id']}", json=kind.body(other_retired_id),
                              headers=auth_headers)
        assert_error(resp, 400)
        got = assert_success(api_client.get(f"{log_url}/{old_log['id']}", headers=auth_headers))["data"]
        assert kind.shown(got) == expected
    finally:
        remove_built_ins(db_connection, kind, [retired_id, other_retired_id])


def test_fitrah_log_keeps_inactive_built_in_while_adding_an_active_practice(
    api_client, auth_headers, db_connection, fitrah_practice_ids
):
    kind = next(k for k in KINDS if k.table == "FitrahPractice")
    tag = uuid.uuid4().hex[:6]
    retired_id = add_built_in(db_connection, "FitrahPractice", f"Retired {tag}")
    try:
        log = assert_created(api_client.post(
            f"{TRACK}/fitrah-practices", json=fitrah_practice_log_payload([retired_id]),
            headers=auth_headers,
        ))["data"]
        set_active(db_connection, "FitrahPractice", retired_id, False)
        active_id = fitrah_practice_ids[0]
        resp = api_client.put(f"{TRACK}/fitrah-practices/{log['id']}",
                              json={"practices": [retired_id, active_id]}, headers=auth_headers)
        ids = sorted(p["practiceId"] for p in assert_success(resp)["data"]["practices"])
        assert ids == sorted([retired_id, active_id])
    finally:
        remove_built_ins(db_connection, kind, [retired_id])
