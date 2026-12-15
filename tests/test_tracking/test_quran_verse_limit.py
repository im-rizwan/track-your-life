"""A Quran reading can't have more verses than its surah. Design issue 65."""

import pytest

from utils.factories import today_str

pytestmark = pytest.mark.tracking

URL = "/api/v1/tracking/quran"


def _activity_id(api_client, headers):
    resp = api_client.get("/api/v1/reference/quran-activity-types", headers=headers)
    assert resp.status_code == 200, resp.text
    return resp.json()["data"][0]["id"]


def _body(api_client, headers, verses, surah=67):
    return {
        "surahNumber": surah,
        "quranActivityTypeId": _activity_id(api_client, headers),
        "versesCount": verses,
        "date": today_str(),
    }


def test_full_surah_allowed(api_client, auth_headers):
    resp = api_client.post(URL, json=_body(api_client, auth_headers, 30), headers=auth_headers)
    assert resp.status_code == 201, resp.text


def test_more_verses_than_surah_refused(api_client, auth_headers):
    resp = api_client.post(URL, json=_body(api_client, auth_headers, 31), headers=auth_headers)
    assert resp.status_code == 422, resp.text
    err = resp.json()["error"]
    assert err["code"] == "VERSES_EXCEED_SURAH"
    assert err["details"] == {"verseCount": 30}


def test_update_checks_the_combined_values(api_client, auth_headers):
    created = api_client.post(
        URL, json=_body(api_client, auth_headers, 100, surah=2), headers=auth_headers
    )
    assert created.status_code == 201, created.text
    log_id = created.json()["data"]["id"]
    # Moving a 100-verse reading to Al-Mulk (30 verses) doesn't fit
    moved = api_client.put(f"{URL}/{log_id}", json={"surahNumber": 67}, headers=auth_headers)
    assert moved.status_code == 422, moved.text
    ok = api_client.put(
        f"{URL}/{log_id}", json={"surahNumber": 67, "versesCount": 10}, headers=auth_headers
    )
    assert ok.status_code == 200, ok.text
