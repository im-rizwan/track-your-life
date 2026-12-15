"""Items that logs still use can't be deleted (QA bug B4).

Before the fix, deleting a skill or an intention returned 204 and erased every
log that used it, and deleting a prayer location or a skill topic returned 204
and quietly cleared it from the logs. The spec documents 409 ITEM_IN_USE.
"""

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.factories import (
    daily_prayer_payload,
    intention_log_payload,
    skill_progress_log_payload,
)

pytestmark = pytest.mark.customization

CUSTOM = "/api/v1/customization"
TRACK = "/api/v1/tracking"


def _in_use(resp, count=1):
    body = assert_error(resp, 409, "ITEM_IN_USE")
    assert body["error"]["details"]["usageCount"] == count
    return body


def test_skill_with_logs_is_kept(api_client, auth_headers, skill_id):
    log = assert_created(
        api_client.post(f"{TRACK}/skills", json=skill_progress_log_payload(skill_id), headers=auth_headers)
    )["data"]

    _in_use(api_client.delete(f"{CUSTOM}/skills/{skill_id}", headers=auth_headers))
    assert_success(api_client.get(f"{TRACK}/skills/{log['id']}", headers=auth_headers))

    # Once the log is gone the skill can go too.
    assert api_client.delete(f"{TRACK}/skills/{log['id']}", headers=auth_headers).status_code == 204
    assert api_client.delete(f"{CUSTOM}/skills/{skill_id}", headers=auth_headers).status_code == 204


def test_skill_topic_with_logs_is_kept(api_client, auth_headers, skill_id, skill_topic_id):
    payload = skill_progress_log_payload(skill_id, skillTopicId=skill_topic_id)
    log = assert_created(api_client.post(f"{TRACK}/skills", json=payload, headers=auth_headers))["data"]

    resp = api_client.delete(
        f"{CUSTOM}/skills/{skill_id}/topics/{skill_topic_id}", headers=auth_headers
    )
    _in_use(resp)
    after = assert_success(api_client.get(f"{TRACK}/skills/{log['id']}", headers=auth_headers))
    assert after["data"]["skillTopicId"] == skill_topic_id


def test_intention_with_logs_is_kept(api_client, auth_headers, intention_id):
    log = assert_created(
        api_client.post(
            f"{TRACK}/intentions", json=intention_log_payload(intention_id), headers=auth_headers
        )
    )["data"]

    _in_use(api_client.delete(f"{CUSTOM}/intentions/{intention_id}", headers=auth_headers))
    assert_success(api_client.get(f"{TRACK}/intentions/{log['id']}", headers=auth_headers))


def test_prayer_location_with_logs_is_kept(api_client, auth_headers, prayer_status_id):
    location = assert_created(
        api_client.post(f"{CUSTOM}/prayer-locations", json={"name": "Uncle's house"}, headers=auth_headers)
    )["data"]
    payload = daily_prayer_payload(prayer_status_id, prayerName="ASR", prayerLocationId=location["id"])
    log = assert_created(api_client.post(f"{TRACK}/prayers/daily", json=payload, headers=auth_headers))["data"]

    _in_use(api_client.delete(f"{CUSTOM}/prayer-locations/{location['id']}", headers=auth_headers))
    after = assert_success(api_client.get(f"{TRACK}/prayers/daily/{log['id']}", headers=auth_headers))
    assert after["data"]["prayerLocationId"] == location["id"]


def test_unused_items_still_delete(api_client, auth_headers, skill_id, intention_id):
    assert api_client.delete(f"{CUSTOM}/skills/{skill_id}", headers=auth_headers).status_code == 204
    assert api_client.delete(f"{CUSTOM}/intentions/{intention_id}", headers=auth_headers).status_code == 204


@pytest.mark.parametrize("slug", ["prayer-locations", "dhikr-types", "fitrah-practices"])
def test_built_in_items_are_403_not_404(api_client, auth_headers, slug):
    items = assert_success(api_client.get(f"{CUSTOM}/{slug}", headers=auth_headers))["data"]
    built_in = next(item for item in items if item["isDefault"])

    resp = api_client.put(f"{CUSTOM}/{slug}/{built_in['id']}", json={"name": "Mine now"}, headers=auth_headers)
    assert_error(resp, 403)
    assert_error(api_client.delete(f"{CUSTOM}/{slug}/{built_in['id']}", headers=auth_headers), 403)


def test_someone_elses_item_is_still_404(api_client, auth_headers, second_auth_headers):
    theirs = assert_created(
        api_client.post(f"{CUSTOM}/dhikr-types", json={"name": "Their dhikr"}, headers=second_auth_headers)
    )["data"]
    assert_error(api_client.delete(f"{CUSTOM}/dhikr-types/{theirs['id']}", headers=auth_headers), 404)
