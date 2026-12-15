"""Names are unique ignoring case, across a person's own items and the built-ins they see.

API check row 26.
"""

import uuid

import pytest

pytestmark = pytest.mark.customization

BUILT_IN_LISTS = [
    "prayer-locations",
    "other-prayer-types",
    "dhikr-types",
    "fasting-types",
    "charity-types",
    "islamic-study-subjects",
    "study-modes",
    "fitness-activities",
    "nutrition-foods",
    "fitrah-practices",
]


def _url(slug):
    return f"/api/v1/customization/{slug}"


def _payload(slug, name):
    body = {"name": name}
    if slug == "other-prayer-types":
        body["requiresRakahCount"] = False
    return body


def _create(api_client, headers, slug, name):
    resp = api_client.post(_url(slug), json=_payload(slug, name), headers=headers)
    assert resp.status_code == 201, resp.text
    return resp.json()["data"]


def _built_in_name(api_client, headers, slug):
    resp = api_client.get(_url(slug), headers=headers)
    assert resp.status_code == 200, resp.text
    return next(i["name"] for i in resp.json()["data"] if i["isDefault"])


def _flip_case(name):
    return name.swapcase()


@pytest.mark.parametrize("slug", BUILT_IN_LISTS)
class TestBuiltInLists:
    def test_create_with_built_in_name_in_other_case_returns_409(
        self, api_client, auth_headers, slug
    ):
        name = _flip_case(_built_in_name(api_client, auth_headers, slug))
        resp = api_client.post(_url(slug), json=_payload(slug, name), headers=auth_headers)
        assert resp.status_code == 409, resp.text

    def test_create_with_own_name_in_other_case_returns_409(
        self, api_client, auth_headers, slug
    ):
        name = f"Clash {uuid.uuid4().hex[:6]}"
        _create(api_client, auth_headers, slug, name)
        resp = api_client.post(
            _url(slug), json=_payload(slug, name.upper()), headers=auth_headers
        )
        assert resp.status_code == 409, resp.text

    def test_rename_to_built_in_name_returns_409(self, api_client, auth_headers, slug):
        item = _create(api_client, auth_headers, slug, f"Rename {uuid.uuid4().hex[:6]}")
        name = _flip_case(_built_in_name(api_client, auth_headers, slug))
        resp = api_client.put(
            f"{_url(slug)}/{item['id']}", json=_payload(slug, name), headers=auth_headers
        )
        assert resp.status_code == 409, resp.text

    def test_rename_changing_only_case_of_own_name_returns_200(
        self, api_client, auth_headers, slug
    ):
        name = f"Same {uuid.uuid4().hex[:6]}"
        item = _create(api_client, auth_headers, slug, name)
        resp = api_client.put(
            f"{_url(slug)}/{item['id']}",
            json=_payload(slug, name.upper()),
            headers=auth_headers,
        )
        assert resp.status_code == 200, resp.text
        assert resp.json()["data"]["name"] == name.upper()

    def test_other_persons_item_does_not_clash(
        self, api_client, auth_headers, second_auth_headers, slug
    ):
        name = f"Mine {uuid.uuid4().hex[:6]}"
        _create(api_client, second_auth_headers, slug, name)
        _create(api_client, auth_headers, slug, name.lower())


class TestSkillsTopicsIntentions:
    def test_skill_name_in_other_case_returns_409(self, api_client, auth_headers):
        _create(api_client, auth_headers, "skills", "Arabic Grammar")
        resp = api_client.post(
            _url("skills"), json={"name": "arabic grammar"}, headers=auth_headers
        )
        assert resp.status_code == 409, resp.text

    def test_skill_rename_to_other_skill_in_other_case_returns_409(
        self, api_client, auth_headers
    ):
        _create(api_client, auth_headers, "skills", "Calligraphy")
        other = _create(api_client, auth_headers, "skills", "Woodwork")
        resp = api_client.put(
            f"{_url('skills')}/{other['id']}",
            json={"name": "CALLIGRAPHY"},
            headers=auth_headers,
        )
        assert resp.status_code == 409, resp.text

    def test_topic_name_in_other_case_returns_409(self, api_client, auth_headers):
        skill = _create(api_client, auth_headers, "skills", "Tajweed")
        topics = f"{_url('skills')}/{skill['id']}/topics"
        assert (
            api_client.post(topics, json={"name": "Madd"}, headers=auth_headers).status_code
            == 201
        )
        resp = api_client.post(topics, json={"name": "MADD"}, headers=auth_headers)
        assert resp.status_code == 409, resp.text

    def test_topic_rename_in_other_case_returns_409(self, api_client, auth_headers):
        skill = _create(api_client, auth_headers, "skills", "Fiqh")
        topics = f"{_url('skills')}/{skill['id']}/topics"
        api_client.post(topics, json={"name": "Wudu"}, headers=auth_headers)
        other = api_client.post(
            topics, json={"name": "Salah"}, headers=auth_headers
        ).json()["data"]
        resp = api_client.patch(
            f"{topics}/{other['id']}", json={"name": "wudu"}, headers=auth_headers
        )
        assert resp.status_code == 409, resp.text

    def test_intention_name_in_other_case_returns_409(self, api_client, auth_headers):
        _create(api_client, auth_headers, "intentions", "Learn to swim")
        resp = api_client.post(
            _url("intentions"), json={"name": "LEARN TO SWIM"}, headers=auth_headers
        )
        assert resp.status_code == 409, resp.text
