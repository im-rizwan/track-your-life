"""A skill log can't end up with a topic from another skill (QA bug B5)."""

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.factories import skill_progress_log_payload

pytestmark = pytest.mark.tracking

CUSTOM = "/api/v1/customization"
SKILLS_LOG = "/api/v1/tracking/skills"


def _other_skill(api_client, headers):
    return assert_created(
        api_client.post(f"{CUSTOM}/skills", json={"name": "Second skill"}, headers=headers)
    )["data"]["id"]


def test_moving_log_to_another_skill_with_old_topic_is_400(
    api_client, auth_headers, skill_id, skill_topic_id
):
    payload = skill_progress_log_payload(skill_id, skillTopicId=skill_topic_id)
    log = assert_created(api_client.post(SKILLS_LOG, json=payload, headers=auth_headers))["data"]
    other = _other_skill(api_client, auth_headers)

    resp = api_client.put(f"{SKILLS_LOG}/{log['id']}", json={"skillId": other}, headers=auth_headers)
    assert_error(resp, 400)
    after = assert_success(api_client.get(f"{SKILLS_LOG}/{log['id']}", headers=auth_headers))["data"]
    assert after["skillId"] == skill_id


def test_moving_log_and_clearing_topic_is_fine(api_client, auth_headers, skill_id, skill_topic_id):
    payload = skill_progress_log_payload(skill_id, skillTopicId=skill_topic_id)
    log = assert_created(api_client.post(SKILLS_LOG, json=payload, headers=auth_headers))["data"]
    other = _other_skill(api_client, auth_headers)

    resp = api_client.put(
        f"{SKILLS_LOG}/{log['id']}", json={"skillId": other, "skillTopicId": None}, headers=auth_headers
    )
    data = assert_success(resp)["data"]
    assert data["skillId"] == other and data["skillTopicId"] is None


def test_moving_log_without_a_topic_is_fine(api_client, auth_headers, skill_id):
    log = assert_created(
        api_client.post(SKILLS_LOG, json=skill_progress_log_payload(skill_id), headers=auth_headers)
    )["data"]
    other = _other_skill(api_client, auth_headers)
    resp = api_client.put(f"{SKILLS_LOG}/{log['id']}", json={"skillId": other}, headers=auth_headers)
    assert assert_success(resp)["data"]["skillId"] == other
