"""Logs and archived list items.

A new log (or task) can't use an archived item: 422 ITEM_ARCHIVED. A log
that already uses the item keeps it, can still be read and listed with the
item's name, and can still be edited, also when the edit sends the same item
again. Switching an existing log to an archived item is refused like a new log.
"""

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.db import get_latest_otp, user_exists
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
    skill_progress_log_payload,
    task_payload,
)

pytestmark = pytest.mark.tracking

CUSTOM = "/api/v1/customization"
TRACK = "/api/v1/tracking"

PRAYERS = ["FAJR", "ASR", "MAGHRIB"]


def _post(api_client, path, payload, headers):
    return assert_created(api_client.post(path, json=payload, headers=headers))["data"]


class Kind:
    """One kind of list item and the log that uses it."""

    def __init__(self, name, log_path, field, rel, payload, create_body=None):
        self.name = name
        self.log_path = log_path
        self.field = field
        self.rel = rel
        self.payload = payload  # (item id, n, ctx) -> log payload
        self.create_body = create_body or {}

    def __repr__(self):
        return self.name


def _rel_name(log, kind):
    """The item's name as the log shows it."""
    if kind.field == "practices":
        return log["practices"][0]["practice"]["name"]
    return log[kind.rel]["name"]


KINDS = [
    Kind(
        "prayer-locations", "prayers/daily", "prayerLocationId", "prayerLocation",
        lambda i, n, c: daily_prayer_payload(c["prayer_status_id"], PRAYERS[n], prayerLocationId=i),
    ),
    Kind(
        "other-prayer-types", "prayers/other", "otherPrayerTypeId", "otherPrayerType",
        lambda i, n, c: other_prayer_payload(i), {"requiresRakahCount": False},
    ),
    Kind("dhikr-types", "dhikr", "dhikrTypeId", "dhikrType", lambda i, n, c: dhikr_log_payload(i)),
    Kind("fasting-types", "fasting", "fastingTypeId", "fastingType", lambda i, n, c: fasting_log_payload(i)),
    Kind("charity-types", "charity", "charityTypeId", "charityType", lambda i, n, c: charity_log_payload(i)),
    Kind(
        "islamic-study-subjects", "islamic-study", "subjectId", "subject",
        lambda i, n, c: islamic_study_log_payload(i, c["study_mode_id"]),
    ),
    Kind(
        "study-modes", "islamic-study", "studyModeId", "studyMode",
        lambda i, n, c: islamic_study_log_payload(c["islamic_study_subject_id"], i),
    ),
    Kind(
        "fitness-activities", "fitness", "fitnessActivityId", "fitnessActivity",
        lambda i, n, c: fitness_log_payload(i),
    ),
    Kind(
        "nutrition-foods", "nutrition", "nutritionFoodId", "nutritionFood",
        lambda i, n, c: nutrition_log_payload(i),
    ),
    Kind(
        "fitrah-practices", "fitrah-practices", "practices", None,
        lambda i, n, c: fitrah_practice_log_payload([i]),
    ),
    Kind("skills", "skills", "skillId", "skill", lambda i, n, c: skill_progress_log_payload(i)),
    Kind(
        "skill-topics", "skills", "skillTopicId", "skillTopic",
        lambda i, n, c: skill_progress_log_payload(c["skill_id"], skillTopicId=i),
    ),
    Kind("intentions", "intentions", "intentionId", "intention", lambda i, n, c: intention_log_payload(i)),
    Kind("intentions", "tasks", "intentionId", "intention", lambda i, n, c: task_payload(intentionId=i)),
]


def _list_url(kind, ctx):
    if kind.name == "skill-topics":
        return f"{CUSTOM}/skills/{ctx['skill_id']}/topics"
    return f"{CUSTOM}/{kind.name}"


def _new_item(api_client, headers, kind, ctx, name):
    item = _post(api_client, _list_url(kind, ctx), {"name": name, **kind.create_body}, headers)
    return item["id"]


def _update_body(kind, item_id):
    return {kind.field: [item_id] if kind.field == "practices" else item_id}


@pytest.fixture
def ctx(api_client, auth_headers, prayer_status_id, islamic_study_subject_id, study_mode_id):
    skill = _post(api_client, f"{CUSTOM}/skills", {"name": "Archive Log Skill"}, auth_headers)
    return {
        "prayer_status_id": prayer_status_id,
        "islamic_study_subject_id": islamic_study_subject_id,
        "study_mode_id": study_mode_id,
        "skill_id": skill["id"],
    }


@pytest.mark.parametrize("kind", KINDS, ids=lambda k: f"{k.name}-{k.log_path.replace('/', '-')}")
def test_logs_and_archived_items(api_client, auth_headers, ctx, kind):
    headers = auth_headers
    archived_id = _new_item(api_client, headers, kind, ctx, "Archived Soon")
    active_id = _new_item(api_client, headers, kind, ctx, "Still Active")
    log_url = f"{TRACK}/{kind.log_path}"

    # A log made before archiving.
    old_log = _post(api_client, log_url, kind.payload(archived_id, 0, ctx), headers)
    archived = assert_success(
        api_client.post(f"{_list_url(kind, ctx)}/{archived_id}/archive", headers=headers)
    )["data"]
    assert archived["archivedAt"] is not None

    # A new log can't use it.
    resp = api_client.post(log_url, json=kind.payload(archived_id, 1, ctx), headers=headers)
    body = assert_error(resp, 422, "ITEM_ARCHIVED")
    assert body["error"]["details"] == {"field": kind.field, "id": archived_id}

    # The old log still reads, lists and shows the item's name.
    got = assert_success(api_client.get(f"{log_url}/{old_log['id']}", headers=headers))["data"]
    assert _rel_name(got, kind) == "Archived Soon"
    items = assert_success(api_client.get(log_url, headers=headers))["data"]["items"]
    listed = next(log for log in items if log["id"] == old_log["id"])
    assert _rel_name(listed, kind) == "Archived Soon"

    # Editing the old log while keeping the archived item still saves.
    resp = api_client.put(
        f"{log_url}/{old_log['id']}", json=_update_body(kind, archived_id), headers=headers
    )
    assert _rel_name(assert_success(resp)["data"], kind) == "Archived Soon"

    # Another log can't be switched to the archived item.
    other_log = _post(api_client, log_url, kind.payload(active_id, 2, ctx), headers)
    resp = api_client.put(
        f"{log_url}/{other_log['id']}", json=_update_body(kind, archived_id), headers=headers
    )
    assert_error(resp, 422, "ITEM_ARCHIVED")

    # Once unarchived it can be used again.
    assert_success(
        api_client.post(f"{_list_url(kind, ctx)}/{archived_id}/unarchive", headers=headers)
    )
    resp = api_client.put(
        f"{log_url}/{other_log['id']}", json=_update_body(kind, archived_id), headers=headers
    )
    assert _rel_name(assert_success(resp)["data"], kind) == "Archived Soon"


def test_log_keeps_its_archived_topic_when_only_the_note_changes(
    api_client, auth_headers, skill_id, skill_topic_id
):
    payload = skill_progress_log_payload(skill_id, skillTopicId=skill_topic_id)
    log = _post(api_client, f"{TRACK}/skills", payload, auth_headers)
    topic_url = f"{CUSTOM}/skills/{skill_id}/topics/{skill_topic_id}"
    assert_success(api_client.post(f"{topic_url}/archive", headers=auth_headers))
    assert_success(api_client.post(f"{CUSTOM}/skills/{skill_id}/archive", headers=auth_headers))

    resp = api_client.put(
        f"{TRACK}/skills/{log['id']}", json={"notes": "Still counts"}, headers=auth_headers
    )
    data = assert_success(resp)["data"]
    assert data["skillTopicId"] == skill_topic_id
    assert data["notes"] == "Still counts"


def test_fitrah_log_keeps_an_archived_practice_and_adds_an_active_one(
    api_client, auth_headers, fitrah_practice_ids
):
    mine = _post(api_client, f"{CUSTOM}/fitrah-practices", {"name": "Archived Practice"}, auth_headers)
    log = _post(
        api_client, f"{TRACK}/fitrah-practices", fitrah_practice_log_payload([mine["id"]]), auth_headers
    )
    assert_success(
        api_client.post(f"{CUSTOM}/fitrah-practices/{mine['id']}/archive", headers=auth_headers)
    )
    resp = api_client.put(
        f"{TRACK}/fitrah-practices/{log['id']}",
        json={"practices": [mine["id"], fitrah_practice_ids[0]]},
        headers=auth_headers,
    )
    practices = {p["practiceId"] for p in assert_success(resp)["data"]["practices"]}
    assert practices == {mine["id"], fitrah_practice_ids[0]}


def test_delete_in_use_offers_archive(api_client, auth_headers, prayer_status_id):
    location = _post(api_client, f"{CUSTOM}/prayer-locations", {"name": "Office"}, auth_headers)
    item_url = f"{CUSTOM}/prayer-locations/{location['id']}"
    payload = daily_prayer_payload(prayer_status_id, "ASR", prayerLocationId=location["id"])
    log = _post(api_client, f"{TRACK}/prayers/daily", payload, auth_headers)

    body = assert_error(api_client.delete(item_url, headers=auth_headers), 409, "ITEM_IN_USE")
    assert body["error"]["details"] == {"usageCount": 1, "canArchive": True}

    assert_success(api_client.post(f"{item_url}/archive", headers=auth_headers))
    # Archiving keeps the logs, so the item is still in use and still can't be
    # deleted; it is already archived, so Archive is no longer offered.
    body = assert_error(api_client.delete(item_url, headers=auth_headers), 409, "ITEM_IN_USE")
    assert body["error"]["details"] == {"usageCount": 1, "canArchive": False}
    listed = assert_success(
        api_client.get(
            f"{CUSTOM}/prayer-locations", headers=auth_headers, params={"includeArchived": "true"}
        )
    )["data"]
    mine = next(item for item in listed if item["id"] == location["id"])
    assert mine["usageCount"] == 1 and mine["archivedAt"] is not None
    after = assert_success(
        api_client.get(f"{TRACK}/prayers/daily/{log['id']}", headers=auth_headers)
    )["data"]
    assert after["prayerLocation"]["name"] == "Office"


def test_day_summary_shows_archived_items(api_client, auth_headers, dhikr_type_id):
    mine = _post(api_client, f"{CUSTOM}/dhikr-types", {"name": "Archived Dhikr"}, auth_headers)
    log = _post(api_client, f"{TRACK}/dhikr", dhikr_log_payload(mine["id"]), auth_headers)
    assert_success(api_client.post(f"{CUSTOM}/dhikr-types/{mine['id']}/archive", headers=auth_headers))
    summary = assert_success(
        api_client.get(f"{TRACK}/summary", headers=auth_headers, params={"date": log["date"][:10]})
    )["data"]
    shown = next(entry for entry in summary["dhikr"] if entry["id"] == log["id"])
    assert shown["dhikrType"]["name"] == "Archived Dhikr"


def test_account_with_archived_items_can_be_deleted(
    api_client, registered_user, auth_headers, db_connection, prayer_status_id
):
    headers = auth_headers
    location = _post(api_client, f"{CUSTOM}/prayer-locations", {"name": "Office"}, headers)
    payload = daily_prayer_payload(prayer_status_id, "ISHA", prayerLocationId=location["id"])
    _post(api_client, f"{TRACK}/prayers/daily", payload, headers)
    assert_success(api_client.post(f"{CUSTOM}/prayer-locations/{location['id']}/archive", headers=headers))
    skill = _post(api_client, f"{CUSTOM}/skills", {"name": "Calligraphy"}, headers)
    topic = _post(api_client, f"{CUSTOM}/skills/{skill['id']}/topics", {"name": "Naskh"}, headers)
    _post(api_client, f"{TRACK}/skills", skill_progress_log_payload(skill["id"], skillTopicId=topic["id"]), headers)
    assert_success(api_client.post(f"{CUSTOM}/skills/{skill['id']}/archive", headers=headers))
    assert_success(
        api_client.post(f"{CUSTOM}/skills/{skill['id']}/topics/{topic['id']}/archive", headers=headers)
    )

    api_client.delete_account_initiate(headers, registered_user["password"])
    db_connection.commit()
    otp = get_latest_otp(db_connection, registered_user["email"], "ACCOUNT_DELETION")
    assert_success(api_client.delete_account_confirm(headers, otp))
    db_connection.commit()

    assert user_exists(db_connection, registered_user["email"]) is False
    cur = db_connection.cursor()
    for table, item_id in [
        ("PrayerLocation", location["id"]),
        ("Skill", skill["id"]),
        ("SkillTopic", topic["id"]),
    ]:
        cur.execute(f'SELECT COUNT(*) FROM "{table}" WHERE id = %s', (item_id,))
        assert cur.fetchone()[0] == 0, f"{table} row survived account deletion"
