import { User } from '@prisma/client';

export interface TokenPayload {
  userId: string;
  email: string;
  /** Session id (RefreshToken row id) */
  sid: string;
  /** User.tokenVersion at issue time */
  tv: number;
}

export interface SessionMeta {
  ipAddress?: string;
  userAgent?: string;
}

export interface AuthTokens {
  accessToken: string;
  refreshToken: string;
}

export interface AuthResponse {
  user: Omit<User, 'password' | 'tokenVersion'>;
  tokens: AuthTokens;
}

export interface DecodedToken {
  userId: string;
  email: string;
  sid?: string;
  tv?: number;
  jti?: string;
  iat: number;
  exp: number;
}

export interface JwtSignOptions {
  expiresIn: string | number;
  algorithm: 'HS256';
}
