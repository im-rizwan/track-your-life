"""Direct database access helpers for test support (OTP retrieval only)."""

import hashlib
import hmac
import os
import time

import psycopg2


def _go_sign_up(user_email: str, purpose: str) -> bytes | None:
    """The Go server makes the account only once the address is confirmed. Until then the code stands with the
    sign-up, under a keyed hash of the address (server/migrations/007_newcomers.sql)."""
    if not os.environ.get("TEST_GO_SERVER") or purpose != "EMAIL_VERIFICATION":
        return None
    return hmac.new(os.environ["JWT_SECRET"].encode(), f"newcomer\n{user_email.lower()}".encode(), hashlib.sha256).digest()


def _wait_for_reset_code(purpose: str) -> None:
    """The Go server makes the code for a new password after it has answered, so that its time tells nothing."""
    if os.environ.get("TEST_GO_SERVER") and purpose == "PASSWORD_RESET":
        time.sleep(0.2)


def get_db_connection(dsn: str):
    """Create a psycopg2 connection from a DATABASE_URL."""
    return psycopg2.connect(dsn)


def get_latest_otp(db_conn, user_email: str, purpose: str) -> str | None:
    """Read the latest unused OTP from the OtpToken table for a given user+purpose."""
    _wait_for_reset_code(purpose)
    cursor = db_conn.cursor()
    if address := _go_sign_up(user_email, purpose):
        cursor.execute("SELECT code_hash FROM accounts.newcomer WHERE address_hash = %s AND code_until > now() ORDER BY created_at DESC LIMIT 1", (address,))
        row = cursor.fetchone()
        cursor.close()
        return row[0] if row else None
    cursor.execute("""
        SELECT ot.token FROM "OtpToken" ot
        JOIN "User" u ON ot."userId" = u.id
        WHERE u.email = %s AND ot.purpose = %s AND ot."isUsed" = false
          AND ot."expiresAt" > NOW()
        ORDER BY ot."createdAt" DESC LIMIT 1
    """, (user_email, purpose))
    row = cursor.fetchone()
    cursor.close()
    return row[0] if row else None


def expire_otp(db_conn, user_email: str, purpose: str) -> int:
    """Backdate all unused OTPs for a user+purpose so they're expired. Returns row count."""
    _wait_for_reset_code(purpose)
    cursor = db_conn.cursor()
    if address := _go_sign_up(user_email, purpose):
        cursor.execute("UPDATE accounts.newcomer SET code_until = now() - interval '1 minute' WHERE address_hash = %s", (address,))
        count = cursor.rowcount
        cursor.close()
        return count
    cursor.execute("""
        UPDATE "OtpToken" ot
        SET "expiresAt" = NOW() - INTERVAL '1 minute'
        WHERE ot."userId" = (SELECT id FROM "User" WHERE email = %s)
          AND ot.purpose = %s AND ot."isUsed" = false
    """, (user_email, purpose))
    count = cursor.rowcount
    cursor.close()
    return count


def get_user_id(db_conn, email: str) -> str | None:
    """Get user ID by email."""
    cursor = db_conn.cursor()
    cursor.execute('SELECT id FROM "User" WHERE email = %s', (email,))
    row = cursor.fetchone()
    cursor.close()
    return row[0] if row else None


def get_user_field(db_conn, email: str, field: str):
    """Get a single field from User by email."""
    cursor = db_conn.cursor()
    cursor.execute(f'SELECT "{field}" FROM "User" WHERE email = %s', (email,))
    row = cursor.fetchone()
    cursor.close()
    return row[0] if row else None


def user_exists(db_conn, email: str) -> bool:
    """Check if a user exists."""
    cursor = db_conn.cursor()
    cursor.execute('SELECT COUNT(*) FROM "User" WHERE email = %s', (email,))
    count = cursor.fetchone()[0]
    cursor.close()
    return count > 0
