"""The juz on a Quran log has to be one the surah is actually in."""

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.factories import quran_log_payload

pytestmark = pytest.mark.tracking

QURAN = "/api/v1/tracking/quran"


def _post(api_client, headers, type_id, **overrides):
    return api_client.post(QURAN, json=quran_log_payload(type_id, **overrides), headers=headers)


def test_juz_outside_the_surah_is_422(api_client, auth_headers, quran_activity_type_id):
    resp = _post(
        api_client, auth_headers, quran_activity_type_id,
        surahName="Al-Baqarah", surahNumber=2, versesCount=10, juzzNumber=4,
    )
    body = assert_error(resp, 422, "JUZ_NOT_IN_SURAH")
    assert body["error"]["details"] == {"juzStart": 1, "juzEnd": 3}


@pytest.mark.parametrize("juz", [15, 16])
def test_both_juz_of_a_surah_that_spans_two_are_fine(
    api_client, auth_headers, quran_activity_type_id, juz
):
    assert_created(
        _post(
            api_client, auth_headers, quran_activity_type_id,
            surahName="Al-Kahf", surahNumber=18, versesCount=10, juzzNumber=juz,
        )
    )


def test_last_surah_in_juz_30_is_fine(api_client, auth_headers, quran_activity_type_id):
    assert_created(
        _post(
            api_client, auth_headers, quran_activity_type_id,
            surahName="An-Nas", surahNumber=114, versesCount=6, juzzNumber=30,
        )
    )


def test_no_juz_is_still_fine(api_client, auth_headers, quran_activity_type_id):
    assert_created(_post(api_client, auth_headers, quran_activity_type_id))


def test_changing_only_the_juz_is_checked(api_client, auth_headers, quran_activity_type_id):
    log = assert_created(
        _post(api_client, auth_headers, quran_activity_type_id, juzzNumber=1)
    )["data"]
    resp = api_client.put(f"{QURAN}/{log['id']}", json={"juzzNumber": 2}, headers=auth_headers)
    assert_error(resp, 422, "JUZ_NOT_IN_SURAH")


def test_changing_only_the_surah_checks_the_saved_juz(
    api_client, auth_headers, quran_activity_type_id
):
    log = assert_created(
        _post(api_client, auth_headers, quran_activity_type_id, juzzNumber=1)
    )["data"]
    resp = api_client.put(
        f"{QURAN}/{log['id']}",
        json={"surahName": "An-Nas", "surahNumber": 114, "versesCount": 6},
        headers=auth_headers,
    )
    assert_error(resp, 422, "JUZ_NOT_IN_SURAH")


def test_changing_surah_and_juz_together_is_fine(
    api_client, auth_headers, quran_activity_type_id
):
    log = assert_created(
        _post(api_client, auth_headers, quran_activity_type_id, juzzNumber=1)
    )["data"]
    resp = api_client.put(
        f"{QURAN}/{log['id']}",
        json={"surahName": "An-Nas", "surahNumber": 114, "versesCount": 6, "juzzNumber": 30},
        headers=auth_headers,
    )
    assert_success(resp)
