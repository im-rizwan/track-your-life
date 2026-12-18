"""A task is planned for a day, which can be up to a year ahead.

Logs can't be dated in the future, but a task is something to do: the app's
"Coming up" list and its day picker plan tasks for days to come. The date
range is one year back to one year ahead.
"""

from datetime import date, timedelta

import pytest

from utils.assertions import assert_created, assert_success, assert_validation_error
from utils.factories import task_payload

pytestmark = pytest.mark.tracking

TASKS_URL = "/api/v1/tracking/tasks"


def _day(offset):
    return (date.today() + timedelta(days=offset)).isoformat()


class TestTaskDates:
    def test_task_planned_for_next_week_is_saved(self, api_client, auth_headers):
        resp = api_client.post(TASKS_URL, json=task_payload(title="Visit Khala", date=_day(7)), headers=auth_headers)
        body = assert_created(resp)
        assert body["data"]["date"].startswith(_day(7))

    def test_task_planned_eleven_months_ahead_is_saved(self, api_client, auth_headers):
        resp = api_client.post(TASKS_URL, json=task_payload(date=_day(330)), headers=auth_headers)
        assert_created(resp)

    def test_task_more_than_a_year_ahead_returns_422(self, api_client, auth_headers):
        resp = api_client.post(TASKS_URL, json=task_payload(date=_day(370)), headers=auth_headers)
        assert_validation_error(resp)

    def test_task_more_than_a_year_back_returns_422(self, api_client, auth_headers):
        resp = api_client.post(TASKS_URL, json=task_payload(date=_day(-370)), headers=auth_headers)
        assert_validation_error(resp)

    def test_task_moved_to_a_later_day(self, api_client, auth_headers):
        created = assert_created(api_client.post(TASKS_URL, json=task_payload(), headers=auth_headers))
        task_id = created["data"]["id"]
        resp = api_client.put(f"{TASKS_URL}/{task_id}", json={"date": _day(3)}, headers=auth_headers)
        body = assert_success(resp)
        assert body["data"]["date"].startswith(_day(3))

    def test_coming_up_range_lists_planned_tasks(self, api_client, auth_headers):
        later = assert_created(api_client.post(TASKS_URL, json=task_payload(title="Later", date=_day(5)), headers=auth_headers))
        assert_created(api_client.post(TASKS_URL, json=task_payload(title="Today"), headers=auth_headers))
        resp = api_client.get(
            TASKS_URL,
            params={"startDate": _day(1), "endDate": _day(60), "limit": 100},
            headers=auth_headers,
        )
        body = assert_success(resp)
        ids = [t["id"] for t in body["data"]["items"]]
        assert ids == [later["data"]["id"]]
