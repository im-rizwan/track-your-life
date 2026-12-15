"""An Idempotency-Key no longer stays stuck after a cut-off request (QA bug B12).

Before the fix, a client that hung up before the response left the key marked
"still being processed" for 24 hours, so every retry got 409 even though the
log had been saved.
"""

import json
import socket
import time
import uuid
from urllib.parse import urlparse

import pytest

from utils.assertions import assert_error
from utils.factories import task_payload

pytestmark = pytest.mark.cross_cutting

TASKS = "/api/v1/tracking/tasks"


def _count_tasks(api_client, headers):
    return api_client.get(TASKS, params={"limit": 100}, headers=headers).json()["data"]["total"]


def _wait_until_saved(db_connection, user_id, key):
    """The saved response is written just after the reply goes out, so wait for it."""
    for _ in range(40):
        with db_connection.cursor() as cur:
            cur.execute(
                'SELECT "statusCode" FROM "IdempotencyKey" WHERE "userId" = %s AND key = %s',
                (user_id, key),
            )
            row = cur.fetchone()
        if row and row[0] is not None:
            return
        time.sleep(0.05)
    raise AssertionError("the first response was never saved")


def _post(api_client, headers, key, payload):
    return api_client.post(TASKS, json=payload, headers={**headers, "Idempotency-Key": key})


def test_client_hang_up_then_retry_replays(api_client, auth_headers):
    key = str(uuid.uuid4())
    payload = task_payload(title="Hang-up test")
    body = json.dumps(payload)
    url = urlparse(api_client.base_url)
    raw = (
        f"POST {TASKS} HTTP/1.1\r\nHost: {url.hostname}\r\n"
        f"Authorization: {auth_headers['Authorization']}\r\nContent-Type: application/json\r\n"
        f"Idempotency-Key: {key}\r\nContent-Length: {len(body)}\r\nConnection: close\r\n\r\n{body}"
    )
    sock = socket.create_connection((url.hostname, url.port))
    # Close with a reset straight after sending, like a phone losing signal.
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, b"\x01\x00\x00\x00\x00\x00\x00\x00")
    sock.sendall(raw.encode())
    sock.close()

    resp = None
    for _ in range(20):
        time.sleep(0.25)
        resp = _post(api_client, auth_headers, key, payload)
        if resp.status_code != 409:
            break
    # Either the first request finished and this is its replay, or it never
    # reached the handler and this one ran; never a stuck 409 or a second task.
    assert resp.status_code == 201, resp.text
    assert _count_tasks(api_client, auth_headers) == 1


def test_fresh_in_progress_key_is_still_409(api_client, auth_headers, registered_user, db_connection):
    key = str(uuid.uuid4())
    payload = task_payload(title="In progress")
    _post(api_client, auth_headers, key, payload)
    _wait_until_saved(db_connection, registered_user["user"]["id"], key)
    with db_connection.cursor() as cur:
        cur.execute(
            'UPDATE "IdempotencyKey" SET "statusCode" = NULL, "responseBody" = NULL '
            'WHERE "userId" = %s AND key = %s',
            (registered_user["user"]["id"], key),
        )
    assert_error(_post(api_client, auth_headers, key, payload), 409, "IDEMPOTENCY_REQUEST_IN_PROGRESS")


def test_stale_in_progress_key_lets_the_retry_run(api_client, auth_headers, registered_user, db_connection):
    """A key left unfinished for over two minutes (server stopped mid-request) is freed."""
    key = str(uuid.uuid4())
    payload = task_payload(title="Stale")
    _post(api_client, auth_headers, key, payload)
    _wait_until_saved(db_connection, registered_user["user"]["id"], key)
    with db_connection.cursor() as cur:
        cur.execute(
            'UPDATE "IdempotencyKey" SET "statusCode" = NULL, "responseBody" = NULL, '
            "\"createdAt\" = NOW() - INTERVAL '10 minutes' "
            'WHERE "userId" = %s AND key = %s',
            (registered_user["user"]["id"], key),
        )
    resp = _post(api_client, auth_headers, key, payload)
    assert resp.status_code == 201, resp.text
    assert resp.headers.get("Idempotent-Replayed") is None

    replay = _post(api_client, auth_headers, key, payload)
    assert replay.status_code == 201
    assert replay.headers.get("Idempotent-Replayed") == "true"
