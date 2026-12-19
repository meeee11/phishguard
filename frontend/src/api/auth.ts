import { apiRequest, apiVoid, apiWithBody } from './client';
import type { AuthMeResponse, AuthUserSummary, ChangePasswordRequest, LoginResponse } from './generated';

export type AuthUser = AuthUserSummary;
export type { AuthMeResponse, LoginResponse };

export const login = (username: string, password: string): Promise<LoginResponse> =>
  apiRequest<LoginResponse>('authLogin', { body: { username, password } });
export const logout = apiVoid('authLogout');
export const getMe = (signal?: AbortSignal): Promise<AuthMeResponse> =>
  apiRequest<AuthMeResponse>('authMe', { signal, skipUnauthorizedEvent: true });
export const changePassword = apiWithBody<LoginResponse, ChangePasswordRequest>('authChangePassword');
