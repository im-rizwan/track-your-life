"""PUT can set an optional field back to empty with null (API check row 20).

Every edit sheet lets people remove a choice, and "Not prayed" hides place
and presence, so the old values must not stay behind.
"""

import pytest

from utils.assertions import assert_created, assert_success
from utils.factories import (
    daily_prayer_payload,
    fitness_log_payload,
    intention_log_payload,
    nutrition_log_payload,
    skill_progress_log_payload,
    sleep_log_payload,
    task_payload,
    today_str,
    yesterday_str,
)

pytestmark = pytest.mark.tracking

BASE = "/api/v1/tracking"


def _create_then_clear(api_client, headers, path, payload, cleared):
    created = assert_created(api_client.post(f"{BASE}/{path}", json=payload, headers=headers))
    log_id = created["data"]["id"]
    for field in cleared:
        assert created["data"][field] is not None, f"{field} was not set on create"

    updated = assert_success(
        api_client.put(
            f"{BASE}/{path}/{log_id}",
            json={field: None for field in cleared},
            headers=headers,
        )
    )
    for field in cleared:
        assert updated["data"][field] is None, f"{field} was not cleared"

    fetched = assert_success(api_client.get(f"{BASE}/{path}/{log_id}", headers=headers))
    for field in cleared:
        assert fetched["data"][field] is None
    return fetched["data"]


def test_daily_prayer_place_presence_and_notes(
    api_client, auth_headers, prayer_status_id, prayer_location_id
):
    payload = daily_prayer_payload(
        prayer_status_id,
        prayerLocationId=prayer_location_id,
        khushuRating=4,
        notes="note",
    )
    _create_then_clear(
        api_client,
        auth_headers,
        "prayers/daily",
        payload,
        ["prayerLocationId", "khushuRating", "notes"],
    )


def test_fitness_intensity_and_unit(
    api_client, auth_headers, fitness_activity_id, fitness_intensity_id
):
    payload = fitness_log_payload(
        fitness_activity_id, fitnessIntensityId=fitness_intensity_id, quantityUnit="km"
    )
    _create_then_clear(
        api_client, auth_headers, "fitness", payload, ["fitnessIntensityId", "quantityUnit"]
    )


def test_nutrition_quantity(api_client, auth_headers, nutrition_food_id):
    payload = nutrition_log_payload(nutrition_food_id, quantity="3")
    _create_then_clear(api_client, auth_headers, "nutrition", payload, ["quantity"])


def test_skill_topic(api_client, auth_headers, skill_id, skill_topic_id):
    payload = skill_progress_log_payload(skill_id, skillTopicId=skill_topic_id)
    _create_then_clear(api_client, auth_headers, "skills", payload, ["skillTopicId"])


def test_sleep_quality(api_client, auth_headers):
    payload = sleep_log_payload(sleepQuality=3)
    _create_then_clear(api_client, auth_headers, "sleep", payload, ["sleepQuality"])


def test_task_intention_priority_and_status(
    api_client, auth_headers, intention_id, task_priority_id, task_status_id
):
    payload = task_payload(
        intentionId=intention_id,
        taskPriorityId=task_priority_id,
        taskStatusId=task_status_id,
    )
    _create_then_clear(
        api_client,
        auth_headers,
        "tasks",
        payload,
        ["intentionId", "taskPriorityId", "taskStatusId"],
    )


def test_intention_hold_start_and_end(api_client, auth_headers, intention_id):
    payload = intention_log_payload(
        intention_id, startDate=yesterday_str(), endDate=today_str()
    )
    _create_then_clear(api_client, auth_headers, "intentions", payload, ["startDate", "endDate"])


def test_clearing_start_date_does_not_trip_the_range_check(
    api_client, auth_headers, intention_id
):
    """Clearing startDate while setting an endDate must not compare against the old start."""
    payload = intention_log_payload(intention_id, startDate=today_str(), endDate=today_str())
    created = assert_created(api_client.post(f"{BASE}/intentions", json=payload, headers=auth_headers))
    resp = api_client.put(
        f"{BASE}/intentions/{created['data']['id']}",
        json={"startDate": None, "endDate": yesterday_str()},
        headers=auth_headers,
    )
    body = assert_success(resp)
    assert body["data"]["startDate"] is None


def test_required_fields_still_reject_null(api_client, auth_headers, prayer_status_id):
    created = assert_created(
        api_client.post(
            f"{BASE}/prayers/daily",
            json=daily_prayer_payload(prayer_status_id),
            headers=auth_headers,
        )
    )
    resp = api_client.put(
        f"{BASE}/prayers/daily/{created['data']['id']}",
        json={"prayerStatusId": None},
        headers=auth_headers,
    )
    assert resp.status_code == 422
