// How long an emailed one-time code stays valid. Email can take a minute or
// more to arrive, so this is generous; guess attempts are limited separately.
export const OTP_TTL_MINUTES = 10;
export const OTP_TTL_MS = OTP_TTL_MINUTES * 60 * 1000;
