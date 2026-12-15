"""Two sleep logs of the same person can't share any time."""

from concurrent.futures import ThreadPoolExecutor

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.factories import sleep_log_payload

pytestmark = pytest.mark.tracking

SLEEP = "/api/v1/tracking/sleep"
# Fixed nights well in the past; each test has its own user.
NIGHT = {"bedtime": "2026-11-01T17:00:00Z", "wakeupTime": "2026-11-02T01:00:00Z"}


def _post(api_client, headers, bedtime, wakeupTime):
    return api_client.post(
        SLEEP, json=sleep_log_payload(bedtime=bedtime, wakeupTime=wakeupTime), headers=headers
    )


@pytest.mark.parametrize(
    "bedtime,wakeup",
    [
        ("2026-11-01T17:00:00Z", "2026-11-02T01:00:00Z"),  # the same night
        ("2026-11-01T23:00:00Z", "2026-11-02T05:00:00Z"),  # starts inside it
        ("2026-11-01T12:00:00Z", "2026-11-01T18:00:00Z"),  # ends inside it
        ("2026-11-01T19:00:00Z", "2026-11-01T20:00:00Z"),  # inside it
        ("2026-11-01T16:00:00Z", "2026-11-02T02:00:00Z"),  # around it
        ("2026-11-01T22:30:00+05:30", "2026-11-02T03:00:00+05:30"),  # same span in IST
    ],
)
def test_overlapping_night_is_409(api_client, auth_headers, bedtime, wakeup):
    first = assert_created(_post(api_client, auth_headers, **NIGHT))["data"]
    body = assert_error(_post(api_client, auth_headers, bedtime, wakeup), 409, "SLEEP_OVERLAP")
    assert body["error"]["details"]["conflictingLogId"] == first["id"]


@pytest.mark.parametrize(
    "bedtime,wakeup",
    [
        ("2026-11-02T01:00:00Z", "2026-11-02T03:00:00Z"),  # starts as it ends
        ("2026-11-01T10:00:00Z", "2026-11-01T17:00:00Z"),  # ends as it starts
        ("2026-11-02T17:00:00Z", "2026-11-03T01:00:00Z"),  # the next night
    ],
)
def test_touching_or_separate_nights_are_fine(api_client, auth_headers, bedtime, wakeup):
    assert_created(_post(api_client, auth_headers, **NIGHT))
    assert_created(_post(api_client, auth_headers, bedtime, wakeup))


def test_other_users_do_not_conflict(api_client, auth_headers, second_auth_headers):
    assert_created(_post(api_client, auth_headers, **NIGHT))
    assert_created(_post(api_client, second_auth_headers, **NIGHT))


def test_moving_a_night_onto_another_is_409(api_client, auth_headers):
    assert_created(_post(api_client, auth_headers, **NIGHT))
    other = assert_created(
        _post(api_client, auth_headers, "2026-11-05T17:00:00Z", "2026-11-06T01:00:00Z")
    )["data"]
    resp = api_client.put(
        f"{SLEEP}/{other['id']}",
        json={"bedtime": "2026-11-01T20:00:00Z", "wakeupTime": "2026-11-02T04:00:00Z"},
        headers=auth_headers,
    )
    assert_error(resp, 409, "SLEEP_OVERLAP")


def test_changing_only_the_wake_time_into_the_next_night_is_409(api_client, auth_headers):
    first = assert_created(_post(api_client, auth_headers, **NIGHT))["data"]
    assert_created(_post(api_client, auth_headers, "2026-11-02T03:00:00Z", "2026-11-02T08:00:00Z"))
    resp = api_client.put(
        f"{SLEEP}/{first['id']}", json={"wakeupTime": "2026-11-02T04:00:00Z"}, headers=auth_headers
    )
    assert_error(resp, 409, "SLEEP_OVERLAP")


def test_a_night_does_not_overlap_itself(api_client, auth_headers):
    log = assert_created(_post(api_client, auth_headers, **NIGHT))["data"]
    resp = api_client.put(
        f"{SLEEP}/{log['id']}", json={"wakeupTime": "2026-11-02T02:00:00Z"}, headers=auth_headers
    )
    assert_success(resp)


def test_other_changes_are_not_blocked(api_client, auth_headers):
    log = assert_created(_post(api_client, auth_headers, **NIGHT))["data"]
    resp = api_client.put(f"{SLEEP}/{log['id']}", json={"sleepQuality": 4}, headers=auth_headers)
    assert_success(resp)


def test_deleting_a_night_frees_its_time(api_client, auth_headers):
    log = assert_created(_post(api_client, auth_headers, **NIGHT))["data"]
    assert api_client.delete(f"{SLEEP}/{log['id']}", headers=auth_headers).status_code in (200, 204)
    assert_created(_post(api_client, auth_headers, **NIGHT))


def test_two_overlapping_nights_sent_at_once_keep_only_one(api_client, auth_headers):
    with ThreadPoolExecutor(max_workers=4) as pool:
        results = list(
            pool.map(lambda _: _post(api_client, auth_headers, **NIGHT).status_code, range(4))
        )
    assert sorted(results) == [201, 409, 409, 409], results
    listed = api_client.get(SLEEP, headers=auth_headers).json()["data"]["items"]
    assert len(listed) == 1
