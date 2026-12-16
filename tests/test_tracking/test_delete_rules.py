"""The database itself refuses to delete an item that logs still use.

The service checks usage before a delete (409 ITEM_IN_USE), but a log saved
between that check and the delete used to be erased (skill, intention) or
quietly cleared (prayer location, skill topic, a task's intention). These
tests delete straight in the database, as that race would, and expect a
foreign key error. Deleting the whole account must still remove everything.
"""

import psycopg2
import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.db import get_latest_otp, user_exists
from utils.factories import (
    daily_prayer_payload,
    dhikr_log_payload,
    intention_log_payload,
    skill_progress_log_payload,
    task_payload,
)

pytestmark = pytest.mark.customization

CUSTOM = "/api/v1/customization"
TRACK = "/api/v1/tracking"


def _db_delete_is_refused(db_connection, table, item_id):
    cur = db_connection.cursor()
    with pytest.raises(psycopg2.errors.ForeignKeyViolation):
        cur.execute(f'DELETE FROM "{table}" WHERE id = %s', (item_id,))
    db_connection.rollback()
    cur.execute(f'SELECT COUNT(*) FROM "{table}" WHERE id = %s', (item_id,))
    assert cur.fetchone()[0] == 1


def _post(api_client, path, payload, headers):
    return assert_created(api_client.post(path, json=payload, headers=headers))["data"]


def test_skill_with_logs_cannot_be_deleted_in_the_database(
    api_client, auth_headers, db_connection, skill_id
):
    _post(api_client, f"{TRACK}/skills", skill_progress_log_payload(skill_id), auth_headers)
    db_connection.commit()
    _db_delete_is_refused(db_connection, "Skill", skill_id)


def test_skill_topic_with_logs_cannot_be_deleted_in_the_database(
    api_client, auth_headers, db_connection, skill_id, skill_topic_id
):
    payload = skill_progress_log_payload(skill_id, skillTopicId=skill_topic_id)
    _post(api_client, f"{TRACK}/skills", payload, auth_headers)
    db_connection.commit()
    _db_delete_is_refused(db_connection, "SkillTopic", skill_topic_id)


def test_skill_whose_topic_another_skills_log_uses_reports_that_log(
    api_client, auth_headers, db_connection, skill_id, skill_topic_id
):
    """Older data can hold a log whose topic belongs to another skill.

    The API refuses such a log now, so the test points an existing log at the
    other skill's topic in the database. Deleting the topic's skill would
    delete the topic, which the database refuses, so the 409 must count that
    log rather than report 0.
    """
    other = _post(api_client, f"{CUSTOM}/skills", {"name": "Other Skill"}, auth_headers)
    log = _post(api_client, f"{TRACK}/skills", skill_progress_log_payload(other["id"]), auth_headers)
    cur = db_connection.cursor()
    cur.execute(
        'UPDATE "SkillProgressLog" SET "skillTopicId" = %s WHERE id = %s',
        (skill_topic_id, log["id"]),
    )
    assert cur.rowcount == 1
    db_connection.commit()

    resp = api_client.delete(f"{CUSTOM}/skills/{skill_id}", headers=auth_headers)
    body = assert_error(resp, 409, "ITEM_IN_USE")
    assert body["error"]["details"] == {"usageCount": 1, "canArchive": True}
    cur.execute('SELECT COUNT(*) FROM "SkillTopic" WHERE id = %s', (skill_topic_id,))
    assert cur.fetchone()[0] == 1


def test_intention_with_logs_cannot_be_deleted_in_the_database(
    api_client, auth_headers, db_connection, intention_id
):
    _post(api_client, f"{TRACK}/intentions", intention_log_payload(intention_id), auth_headers)
    db_connection.commit()
    _db_delete_is_refused(db_connection, "Intention", intention_id)


def test_intention_with_tasks_cannot_be_deleted_in_the_database(
    api_client, auth_headers, db_connection, intention_id
):
    _post(api_client, f"{TRACK}/tasks", task_payload(intentionId=intention_id), auth_headers)
    db_connection.commit()
    _db_delete_is_refused(db_connection, "Intention", intention_id)


def test_prayer_location_with_logs_cannot_be_deleted_in_the_database(
    api_client, auth_headers, db_connection, prayer_status_id
):
    location = _post(api_client, f"{CUSTOM}/prayer-locations", {"name": "Office"}, auth_headers)
    payload = daily_prayer_payload(
        prayer_status_id, prayer_name="MAGHRIB", prayerLocationId=location["id"]
    )
    _post(api_client, f"{TRACK}/prayers/daily", payload, auth_headers)
    db_connection.commit()
    _db_delete_is_refused(db_connection, "PrayerLocation", location["id"])


def test_deleting_the_account_removes_items_that_logs_use(
    api_client, registered_user, auth_headers, db_connection, prayer_status_id
):
    headers = auth_headers
    skill = _post(api_client, f"{CUSTOM}/skills", {"name": "Calligraphy"}, headers)
    topic = _post(api_client, f"{CUSTOM}/skills/{skill['id']}/topics", {"name": "Naskh"}, headers)
    _post(
        api_client,
        f"{TRACK}/skills",
        skill_progress_log_payload(skill["id"], skillTopicId=topic["id"]),
        headers,
    )
    intention = _post(api_client, f"{CUSTOM}/intentions", {"name": "Patience"}, headers)
    _post(api_client, f"{TRACK}/intentions", intention_log_payload(intention["id"]), headers)
    _post(api_client, f"{TRACK}/tasks", task_payload(intentionId=intention["id"]), headers)
    location = _post(api_client, f"{CUSTOM}/prayer-locations", {"name": "Office"}, headers)
    _post(
        api_client,
        f"{TRACK}/prayers/daily",
        daily_prayer_payload(prayer_status_id, prayer_name="ISHA", prayerLocationId=location["id"]),
        headers,
    )
    dhikr = _post(api_client, f"{CUSTOM}/dhikr-types", {"name": "Morning adhkar"}, headers)
    _post(api_client, f"{TRACK}/dhikr", dhikr_log_payload(dhikr["id"]), headers)

    api_client.delete_account_initiate(headers, registered_user["password"])
    db_connection.commit()
    otp = get_latest_otp(db_connection, registered_user["email"], "ACCOUNT_DELETION")
    assert_success(api_client.delete_account_confirm(headers, otp))
    db_connection.commit()

    assert user_exists(db_connection, registered_user["email"]) is False
    cur = db_connection.cursor()
    for table, item_id in [
        ("Skill", skill["id"]),
        ("SkillTopic", topic["id"]),
        ("Intention", intention["id"]),
        ("PrayerLocation", location["id"]),
        ("DhikrType", dhikr["id"]),
    ]:
        cur.execute(f'SELECT COUNT(*) FROM "{table}" WHERE id = %s', (item_id,))
        assert cur.fetchone()[0] == 0, f"{table} row survived account deletion"
