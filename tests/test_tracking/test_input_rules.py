"""Small input rules found in QA (bugs B3, B9 and B10)."""

from datetime import datetime, timedelta, timezone

import pytest

from utils.assertions import assert_created, assert_success, assert_validation_error
from utils.factories import fitness_log_payload, sleep_log_payload, task_payload

pytestmark = pytest.mark.tracking

FITNESS = "/api/v1/tracking/fitness"
SLEEP = "/api/v1/tracking/sleep"
TASKS = "/api/v1/tracking/tasks"
IST = timezone(timedelta(hours=5, minutes=30))


def _iso_ist(dt):
    return dt.astimezone(IST).isoformat(timespec="seconds")


def test_sleep_times_with_a_utc_offset_are_accepted(api_client, auth_headers):
    """Phones send local times such as 2026-12-14T23:00:00+05:30; these used to be 422."""
    wake = datetime.now(timezone.utc) - timedelta(minutes=5)
    payload = sleep_log_payload(bedtime=_iso_ist(wake - timedelta(hours=7)), wakeupTime=_iso_ist(wake))
    log = assert_created(api_client.post(SLEEP, json=payload, headers=auth_headers))["data"]

    saved_bed = datetime.fromisoformat(log["bedtime"].replace("Z", "+00:00"))
    assert abs((saved_bed - (wake - timedelta(hours=7))).total_seconds()) < 1


def test_sleep_update_accepts_an_offset(api_client, auth_headers):
    log = assert_created(api_client.post(SLEEP, json=sleep_log_payload(), headers=auth_headers))["data"]
    bed = datetime.fromisoformat(log["bedtime"].replace("Z", "+00:00"))
    wake = bed + timedelta(hours=6)
    resp = api_client.put(f"{SLEEP}/{log['id']}", json={"wakeupTime": _iso_ist(wake)}, headers=auth_headers)
    assert_success(resp)


def test_sleep_times_without_any_zone_are_still_refused(api_client, auth_headers):
    payload = sleep_log_payload(bedtime="2026-01-01T23:00:00", wakeupTime="2026-01-02T06:00:00")
    assert_validation_error(api_client.post(SLEEP, json=payload, headers=auth_headers))


@pytest.mark.parametrize("title", ["   ", "\t\n"])
def test_blank_task_title_is_refused(api_client, auth_headers, title):
    assert_validation_error(api_client.post(TASKS, json=task_payload(title=title), headers=auth_headers))


def test_blank_task_title_on_update_is_refused(api_client, auth_headers):
    task = assert_created(api_client.post(TASKS, json=task_payload(), headers=auth_headers))["data"]
    assert_validation_error(api_client.put(f"{TASKS}/{task['id']}", json={"title": "  "}, headers=auth_headers))


def test_task_title_is_trimmed(api_client, auth_headers):
    task = assert_created(api_client.post(TASKS, json=task_payload(title="  Call Ammi  "), headers=auth_headers))
    assert task["data"]["title"] == "Call Ammi"


def test_task_title_over_200_characters_is_refused(api_client, auth_headers):
    assert_validation_error(api_client.post(TASKS, json=task_payload(title="a" * 201), headers=auth_headers))


def test_huge_fitness_quantity_is_422_not_500(api_client, auth_headers, fitness_activity_id):
    payload = fitness_log_payload(fitness_activity_id, quantity=3_000_000_000)
    assert_validation_error(api_client.post(FITNESS, json=payload, headers=auth_headers))


def test_fitness_quantity_at_the_cap_is_saved(api_client, auth_headers, fitness_activity_id):
    payload = fitness_log_payload(fitness_activity_id, quantity=1_000_000)
    assert_created(api_client.post(FITNESS, json=payload, headers=auth_headers))


def test_huge_fitness_quantity_on_update_is_422(api_client, auth_headers, fitness_activity_id):
    log = assert_created(
        api_client.post(FITNESS, json=fitness_log_payload(fitness_activity_id), headers=auth_headers)
    )["data"]
    resp = api_client.put(f"{FITNESS}/{log['id']}", json={"quantity": 1_000_001}, headers=auth_headers)
    assert_validation_error(resp)
