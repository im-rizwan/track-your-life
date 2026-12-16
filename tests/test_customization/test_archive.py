"""Archiving list items (prayer locations, dhikr types, skills, ...).

An item that logs still use can't be deleted, so it is archived instead: it
leaves the lists and pickers but stays on its logs. Archive and unarchive are
POST .../{id}/archive and POST .../{id}/unarchive, they change nothing when
the item is already in that state, and only the owner's own items can be
archived (built-ins get 403, other people's items 404).
"""

import pytest

from utils.assertions import (
    assert_created,
    assert_error,
    assert_forbidden,
    assert_not_found,
    assert_success,
    assert_validation_error,
)
from utils.factories import intention_log_payload, task_payload

pytestmark = pytest.mark.customization

CUSTOM = "/api/v1/customization"
TRACK = "/api/v1/tracking"
NONEXISTENT_ID = "clxxxxxxxxxxxxxxxxxxxxxxxxx"

# (slug, create payload) for every list that holds built-in items next to your own
BUILT_IN_LISTS = [
    ("prayer-locations", {"name": "Archive Office"}),
    ("other-prayer-types", {"name": "Archive Prayer", "requiresRakahCount": False}),
    ("dhikr-types", {"name": "Archive Dhikr"}),
    ("fasting-types", {"name": "Archive Fast"}),
    ("charity-types", {"name": "Archive Charity"}),
    ("islamic-study-subjects", {"name": "Archive Subject"}),
    ("study-modes", {"name": "Archive Mode"}),
    ("fitness-activities", {"name": "Archive Activity"}),
    ("nutrition-foods", {"name": "Archive Food"}),
    ("fitrah-practices", {"name": "Archive Practice"}),
]

ALL_KINDS = [slug for slug, _ in BUILT_IN_LISTS] + ["skills", "skill-topics", "intentions"]


def _create(api_client, headers, kind):
    """Creates one item of a kind; returns (item, list URL, item URL)."""
    if kind == "skill-topics":
        skill = assert_created(
            api_client.post(f"{CUSTOM}/skills", json={"name": "Archive Skill"}, headers=headers)
        )["data"]
        list_url = f"{CUSTOM}/skills/{skill['id']}/topics"
        item = assert_created(
            api_client.post(list_url, json={"name": "Archive Topic"}, headers=headers)
        )["data"]
        return item, list_url, f"{list_url}/{item['id']}"
    payload = dict(BUILT_IN_LISTS)[kind] if kind in dict(BUILT_IN_LISTS) else {"name": "Archive Me"}
    list_url = f"{CUSTOM}/{kind}"
    item = assert_created(api_client.post(list_url, json=payload, headers=headers))["data"]
    return item, list_url, f"{list_url}/{item['id']}"


def _ids(api_client, headers, list_url, **params):
    data = assert_success(api_client.get(list_url, headers=headers, params=params))["data"]
    return {item["id"]: item for item in data}


@pytest.mark.parametrize("kind", ALL_KINDS)
def test_archive_and_unarchive_round_trip(api_client, auth_headers, kind):
    item, list_url, item_url = _create(api_client, auth_headers, kind)
    assert item["archivedAt"] is None
    assert item["id"] in _ids(api_client, auth_headers, list_url)

    archived = assert_success(api_client.post(f"{item_url}/archive", headers=auth_headers))["data"]
    assert archived["id"] == item["id"]
    assert archived["name"] == item["name"]
    assert archived["archivedAt"] is not None

    # Archiving again changes nothing, the first time is kept.
    again = assert_success(api_client.post(f"{item_url}/archive", headers=auth_headers))["data"]
    assert again["archivedAt"] == archived["archivedAt"]

    # Left out of the list by default, shown with includeArchived=true.
    assert item["id"] not in _ids(api_client, auth_headers, list_url)
    assert item["id"] not in _ids(api_client, auth_headers, list_url, includeArchived="false")
    listed = _ids(api_client, auth_headers, list_url, includeArchived="true")
    assert listed[item["id"]]["archivedAt"] == archived["archivedAt"]
    assert listed[item["id"]]["usageCount"] == 0

    restored = assert_success(api_client.post(f"{item_url}/unarchive", headers=auth_headers))["data"]
    assert restored["archivedAt"] is None
    restored = assert_success(api_client.post(f"{item_url}/unarchive", headers=auth_headers))["data"]
    assert restored["archivedAt"] is None
    assert _ids(api_client, auth_headers, list_url)[item["id"]]["archivedAt"] is None


@pytest.mark.parametrize("slug,payload", BUILT_IN_LISTS)
def test_built_in_items_cannot_be_archived(api_client, auth_headers, slug, payload):
    data = assert_success(api_client.get(f"{CUSTOM}/{slug}", headers=auth_headers))["data"]
    built_in = next(item for item in data if item["isDefault"])
    for action in ("archive", "unarchive"):
        assert_forbidden(
            api_client.post(f"{CUSTOM}/{slug}/{built_in['id']}/{action}", headers=auth_headers)
        )
    after = _ids(api_client, auth_headers, f"{CUSTOM}/{slug}")
    assert after[built_in["id"]]["archivedAt"] is None


@pytest.mark.parametrize("kind", ALL_KINDS)
def test_other_peoples_items_are_not_found(
    api_client, auth_headers, second_auth_headers, kind
):
    item, list_url, item_url = _create(api_client, auth_headers, kind)
    for action in ("archive", "unarchive"):
        assert_not_found(api_client.post(f"{item_url}/{action}", headers=second_auth_headers))
    assert _ids(api_client, auth_headers, list_url)[item["id"]]["archivedAt"] is None


@pytest.mark.parametrize("kind", ["dhikr-types", "skills", "intentions"])
def test_unknown_item_is_not_found(api_client, auth_headers, kind):
    resp = api_client.post(f"{CUSTOM}/{kind}/{NONEXISTENT_ID}/archive", headers=auth_headers)
    assert_not_found(resp)


def test_unknown_topic_is_not_found(api_client, auth_headers):
    _, list_url, _ = _create(api_client, auth_headers, "skill-topics")
    assert_not_found(api_client.post(f"{list_url}/{NONEXISTENT_ID}/archive", headers=auth_headers))


def test_bad_id_is_a_validation_error(api_client, auth_headers):
    resp = api_client.post(f"{CUSTOM}/dhikr-types/not-an-id/archive", headers=auth_headers)
    assert_validation_error(resp)


def test_archive_needs_sign_in(api_client):
    resp = api_client.post(f"{CUSTOM}/skills/{NONEXISTENT_ID}/archive")
    assert resp.status_code == 401


def test_include_archived_must_be_true_or_false(api_client, auth_headers):
    resp = api_client.get(
        f"{CUSTOM}/dhikr-types", headers=auth_headers, params={"includeArchived": "yes"}
    )
    assert_validation_error(resp)


def test_archived_topics_are_left_out_of_the_topic_list(api_client, auth_headers):
    topic, list_url, item_url = _create(api_client, auth_headers, "skill-topics")
    other = assert_created(
        api_client.post(list_url, json={"name": "Still Active"}, headers=auth_headers)
    )["data"]
    assert_success(api_client.post(f"{item_url}/archive", headers=auth_headers))
    shown = _ids(api_client, auth_headers, list_url)
    assert other["id"] in shown and topic["id"] not in shown
    assert topic["id"] in _ids(api_client, auth_headers, list_url, includeArchived="true")


@pytest.mark.parametrize("kind", ["dhikr-types", "skills", "skill-topics", "intentions"])
def test_archived_name_stays_taken(api_client, auth_headers, kind):
    """An archived item keeps its name, so a new item can't take it; unarchive it instead.

    The 409 keeps its code and message and adds details naming the archived
    item, so the app can offer Unarchive. Renaming another item to that name
    gets the same answer.
    """
    item, list_url, item_url = _create(api_client, auth_headers, kind)
    assert_success(api_client.post(f"{item_url}/archive", headers=auth_headers))
    expected = {"archived": True, "id": item["id"]}

    created = api_client.post(list_url, json={"name": item["name"].upper()}, headers=auth_headers)
    body = assert_error(created, 409, "OPERATIONAL_ERROR")
    assert body["error"]["message"] == "An item with this name already exists"
    assert body["error"]["details"] == expected

    other = assert_created(
        api_client.post(list_url, json={"name": "Some Other Name"}, headers=auth_headers)
    )["data"]
    update = api_client.patch if kind == "skill-topics" else api_client.put
    renamed = update(f"{list_url}/{other['id']}", json={"name": item["name"]}, headers=auth_headers)
    assert assert_error(renamed, 409)["error"]["details"] == expected


@pytest.mark.parametrize("kind", ["dhikr-types", "skills", "skill-topics", "intentions"])
def test_active_name_clash_has_no_details(api_client, auth_headers, kind):
    item, list_url, _ = _create(api_client, auth_headers, kind)
    resp = api_client.post(list_url, json={"name": item["name"]}, headers=auth_headers)
    assert "details" not in assert_error(resp, 409)["error"]


def test_built_in_name_clash_has_no_details(api_client, auth_headers):
    data = assert_success(api_client.get(f"{CUSTOM}/dhikr-types", headers=auth_headers))["data"]
    built_in = next(item for item in data if item["isDefault"])
    resp = api_client.post(
        f"{CUSTOM}/dhikr-types", json={"name": built_in["name"]}, headers=auth_headers
    )
    assert "details" not in assert_error(resp, 409)["error"]


@pytest.mark.parametrize("kind", ["skills", "skill-topics", "intentions", "dhikr-types"])
def test_unused_archived_item_can_still_be_deleted(api_client, auth_headers, kind):
    item, list_url, item_url = _create(api_client, auth_headers, kind)
    assert_success(api_client.post(f"{item_url}/archive", headers=auth_headers))
    assert api_client.delete(item_url, headers=auth_headers).status_code == 204
    assert item["id"] not in _ids(api_client, auth_headers, list_url, includeArchived="true")


def test_intention_in_use_offers_archive(api_client, auth_headers):
    intention, _, item_url = _create(api_client, auth_headers, "intentions")
    assert_created(
        api_client.post(
            f"{TRACK}/intentions", json=intention_log_payload(intention["id"]), headers=auth_headers
        )
    )
    assert_created(
        api_client.post(
            f"{TRACK}/tasks", json=task_payload(intentionId=intention["id"]), headers=auth_headers
        )
    )
    body = assert_error(api_client.delete(item_url, headers=auth_headers), 409, "ITEM_IN_USE")
    assert body["error"]["details"] == {"usageCount": 2, "canArchive": True}
